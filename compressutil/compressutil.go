// Package compressutil a plugin to handle compression and decompression tasks
package compressutil

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"fmt"
	"io"
	"log"
)

// ReaderError for notating that an error occurred while reading compressed data.
type ReaderError struct {
	cause error
}

// Error implements the error interface.
func (readerError *ReaderError) Error() string {
	return fmt.Sprintf("unable to read compressed data: %v", readerError.cause)
}

// Unwrap returns the failure this error was built from, so that errors.Is and
// errors.As can reach it.
func (readerError *ReaderError) Unwrap() error {
	return readerError.cause
}

// Decode returns the body in body, decoded from the given Content-Encoding. A
// body in an encoding it does not decode, identity included, comes back as it
// is.
//
// That last case returns body's own bytes, not a copy: it drains body as a read
// would, and the result is valid until the next write to body. A copy would
// hold the whole body in memory a second time for every rewritten response.
func Decode(body *bytes.Buffer, encoding string) ([]byte, error) {
	switch encoding {
	case Deflate:
		return decodeDeflate(body.Bytes())

	case Gzip:
		return decodeGzip(body)

	default:
		return body.Next(body.Len()), nil
	}
}

// decodeGzip reads a Content-Encoding: gzip body.
//
// Both failures are reported as a ReaderError: a body can fail on its header or
// part way through the stream -- a truncated response has a valid header and
// then ends -- and callers matching on the error type should not have to care
// which of the two happened.
func decodeGzip(byteReader *bytes.Buffer) ([]byte, error) {
	gzipReader, err := gzip.NewReader(byteReader)
	if err != nil {
		return nil, &ReaderError{cause: err}
	}

	decoded, err := io.ReadAll(gzipReader)
	if err != nil {
		return nil, &ReaderError{cause: err}
	}

	return decoded, nil
}

// decodeDeflate reads a Content-Encoding: deflate body.
//
// HTTP defines deflate as the zlib format of RFC 1950, but raw DEFLATE
// (RFC 1951) with no zlib wrapper is common in the wild -- this plugin itself
// emitted it before the matching encode fix -- so either has to decode. The
// fallback covers the whole read rather than only the header check, because a
// raw stream can begin with two bytes that happen to pass as a zlib header.
func decodeDeflate(data []byte) ([]byte, error) {
	if zlibReader, err := zlib.NewReader(bytes.NewReader(data)); err == nil {
		if decoded, err := io.ReadAll(zlibReader); err == nil {
			return decoded, nil
		}
	}

	decoded, err := io.ReadAll(flate.NewReader(bytes.NewReader(data)))
	if err != nil {
		return nil, &ReaderError{cause: err}
	}

	return decoded, nil
}

// Encode data in a []byte based on supplied encoding.
func Encode(data []byte, encoding string) ([]byte, error) {
	var buf bytes.Buffer

	switch encoding {
	case Gzip:
		return compress(data, &buf, gzip.NewWriter(&buf))

	// HTTP's Content-Encoding: deflate asks for the zlib format of RFC 1950.
	// This used to call compress/flate and emit raw DEFLATE instead; that
	// round-tripped through this plugin's own decoder but would not decode
	// anywhere that took the spec literally.
	case Deflate:
		return compress(data, &buf, zlib.NewWriter(&buf))

	default:
		return data, nil
	}
}

// compress writes bodyBytes through writer and returns what buf collected.
// Closing the writer is what flushes the final block and the format's trailer,
// so it has to happen before the buffer is read.
func compress(bodyBytes []byte, buf *bytes.Buffer, writer io.WriteCloser) ([]byte, error) {
	if _, err := writer.Write(bodyBytes); err != nil {
		log.Printf("unable to recompress rewrited body: %v", err)

		return nil, err
	}

	if err := writer.Close(); err != nil {
		log.Printf("unable to close compression writer: %v", err)

		return nil, err
	}

	return buf.Bytes(), nil
}
