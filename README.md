# Rewrite Body

[![Main](https://github.com/kelnei/rewrite-body/actions/workflows/main.yml/badge.svg)](https://github.com/kelnei/rewrite-body/actions/workflows/main.yml)

A [Traefik](https://traefik.io) middleware plugin that rewrites HTTP response
bodies with regular expressions — including bodies that arrive `gzip` or
`deflate` encoded, which it decodes, rewrites and re-encodes on the way through.

> **Fork notice.** This is a maintained fork of
> [packruler/rewrite-body](https://github.com/packruler/rewrite-body) at v1.2.0,
> which is itself a fork of Traefik's
> [plugin-rewritebody](https://github.com/traefik/plugin-rewritebody). Neither
> has taken a commit since November 2022. This one is kept working against
> current Traefik: v1.3.1 is verified against Traefik 3.8.1, compiled and under
> both of Traefik's Yaegi runtimes. See [`CHANGELOG.md`](CHANGELOG.md) for what
> changed and [`NOTICE`](NOTICE) for every modification relative to upstream.

## What it is good for

* **Repointing absolute URLs baked into content.** A database restored from
  production is full of production hostnames; rewriting them in the response
  lets a staging or development environment serve that data as-is, instead of
  running search-and-replace over the database after every restore.
* **Injecting markup into pages you do not control.** Adding a stylesheet or a
  script before `</head>` in an application you cannot patch.
* **Correcting a string an upstream hard-codes.** A wrong link, a stale brand
  name, a scheme that should be `https`.

It works on any response body the plugin is allowed to buffer — see
[How it works](#how-it-works) for exactly which those are, and
[Operating notes](#operating-notes) for what it costs.

## Requirements

Traefik v3, verified against 3.8.1 with Yaegi v0, the default runtime, and with
the experimental Yaegi v2. The plugin has no Go dependencies.

## Installation

Plugins are declared in Traefik's **static** configuration. Load a tagged
release:

```yaml
experimental:
  plugins:
    rewrite-body:
      moduleName: "github.com/kelnei/rewrite-body"
      version: "v1.3.1"
```

Or run it from a working copy — mount the source at
`/plugins-local/src/github.com/kelnei/rewrite-body` and declare it local.
Traefik builds a local plugin at startup, so restart Traefik after changing the
source:

```yaml
experimental:
  localPlugins:
    rewrite-body:
      moduleName: "github.com/kelnei/rewrite-body"
```

Either way, middleware references in the dynamic configuration use the map name
you chose (`rewrite-body` above), not the module path.

## Configuration

Create a [middleware](https://doc.traefik.io/traefik/middlewares/overview/) in
the dynamic configuration and attach it to a router. Every option below is
shown with its default:

```yaml
http:
  routers:
    my-router:
      rule: "Host(`localhost`)"
      service: my-service
      middlewares:
        - rewrite-foo

  middlewares:
    rewrite-foo:
      plugin:
        rewrite-body:
          # Applied in order: each pattern sees the output of the one before it.
          rewrites:
            - regex: "foo"
              replacement: "bar"

          # Keep the upstream Last-Modified on responses this plugin rewrites.
          # Defaults to false, which removes it, because a rewritten body is no
          # longer the one that header describes. A response the plugin forwards
          # untouched always keeps it.
          lastModified: false

          # Trace: -2, Debug: -1, Info: 0, Warning: 1, Error: 2.
          # Debug logs the per-request routing decisions: method, host, path and
          # the Accept, Accept-Encoding and Upgrade headers, but not the other
          # headers or the query string. Trace additionally dumps every response
          # body before and after rewriting, so it is for one-off debugging, not
          # a busy route, and its output holds whatever the pages hold, personal
          # data and tokens included.
          logLevel: 0

          # Which responses are considered at all.
          monitoring:
            # Matched against the response Content-Type as a substring, so
            # text/html covers "text/html; charset=utf-8". Wildcards are not
            # supported here -- write the types out.
            types:
              - text/html
            # Matched exactly, and always ALL CAPS. HEAD is never processed
            # whatever this says: its response has no body to rewrite.
            methods:
              - GET
```

| Option | Type | Default | Notes |
| --- | --- | --- | --- |
| `rewrites[].regex` | string | — | [RE2](https://github.com/google/re2/wiki/Syntax) syntax, as in Go's `regexp`. Applied to the whole body, so a match may span the writes the backend made. |
| `rewrites[].replacement` | string | — | `$1` and `${name}` expand to submatches; use `$$` for a literal `$`. |
| `lastModified` | bool | `false` | `false` removes `Last-Modified` from rewritten responses. |
| `logLevel` | int8 | `0` (Info) | `-2` Trace, `-1` Debug, `0` Info, `1` Warning, `2` Error. |
| `monitoring.types` | []string | `["text/html"]` | Substring match on the response `Content-Type`. |
| `monitoring.methods` | []string | `["GET"]` | Exact match. `HEAD` is always excluded. |

### Example: repoint production URLs at a staging host

```yaml
http:
  middlewares:
    stage-urls:
      plugin:
        rewrite-body:
          monitoring:
            types:
              - text/html
              - application/json
          rewrites:
            # Absolute URLs, keeping the path.
            - regex: "https://www\\.example\\.com"
              replacement: "https://stage.example.com"
            # Protocol-relative and escaped forms as they appear in JSON.
            - regex: "https:\\\\/\\\\/www\\.example\\.com"
              replacement: "https:\\/\\/stage.example.com"
```

### Example: inject a stylesheet

```yaml
http:
  middlewares:
    inject-css:
      plugin:
        rewrite-body:
          rewrites:
            - regex: "</head>"
              replacement: '<link rel="stylesheet" href="/custom.css"></head>'
```

## How it works

### Which responses are processed

A response is rewritten only when all of the following hold. They are checked in
order of cost, cheapest first:

1. The request method is in `monitoring.methods`, and is not `HEAD`.
2. The request is not a WebSocket upgrade: a `Connection` header listing
   `upgrade` together with an `Upgrade` header listing `websocket`, in any case.
3. The request's `Accept` header does not rule out every monitored type. `*/*`,
   a range such as `text/*`, and a missing header are all open-ended and pass
   this gate — `Accept` states what a client would like, not what the response
   will be, so it can only be used to skip requests that clearly want something
   else. This is why `fetch` and `XMLHttpRequest` responses are rewritten.
4. The response `Content-Type` names one of `monitoring.types`. This is the
   check that actually decides.
5. The response `Content-Encoding` is one of `gzip`, `deflate`, `identity`, or
   absent.

### What happens to everything else

Anything failing 4 or 5 is forwarded to the client as the backend sent it —
write by write, headers untouched, including the `Content-Length` and
`Last-Modified` it arrived with. Nothing is buffered, so a download or an
open-ended stream that happens to reach the plugin costs no memory here and is
not held back.

Anything failing 1 to 3 never reaches the plugin's writer at all.

### Encodings

| `Content-Encoding` | Handling |
| --- | --- |
| absent, `identity` | Rewritten directly. |
| `gzip` | Decoded with [`compress/gzip`](https://pkg.go.dev/compress/gzip), rewritten, re-encoded. |
| `deflate` | Decoded and re-encoded with [`compress/zlib`](https://pkg.go.dev/compress/zlib), since HTTP's `deflate` means the zlib format of RFC 1950. A body arriving as bare RFC 1951 DEFLATE without the zlib wrapper is also decoded, because plenty of servers send it that way. |
| anything else, `br` included | Forwarded untouched. |

If a body cannot be decoded, or cannot be re-encoded after rewriting, the
original response is sent instead. The rewrite is abandoned rather than the body
truncated.

### Headers

`Content-Length` is dropped from a rewritten response, because the rewrite
changes the length; the final write establishes the new one. Forwarded responses
keep theirs.

`Vary: Accept` is added to a rewritten response, because the request's `Accept`
header decided whether the body was rewritten and a shared cache has to keep
those copies apart. It goes in after the backend has set its own headers, as an
extra `Vary` line beside any the backend sent, and is left out when `Vary`
already lists `Accept` or `*`. A forwarded response does not get it on this
path: those bytes are the same whatever the request accepted.

A request that gate 3 skips is different, because the plugin has to answer
before the backend has said what it is sending. It gets `Vary: Accept` before
the call, whatever the response turns out to be. That keeps a cache from
serving the unrewritten page to a client that asked for HTML, at a price:

* A cache that keys on the exact `Accept` string, as nginx, Varnish and Fastly
  do by default, holds one copy per distinct value, for these responses and for
  the images and downloads that happened to be requested with a narrow `Accept`.
* A CDN that ignores `Vary`, or honors it only for a short list of headers,
  cannot tell the copies apart. Check how yours treats it.
* A handler further down the chain that replaces `Vary` rather than adding to it
  drops the value on this path. It cannot on the rewrite path.

## Operating notes

* **A rewritten response is buffered in full.** A regular expression can match
  across the writes a backend makes, so the whole body has to be present before
  any pattern runs. Budget five to six times the body's size in memory per
  in-flight rewritten request: against Traefik 3.8.1 under Yaegi v0, one
  100 MiB rewrite raised Traefik's peak memory by 520 to 650 MB. To bound it,
  chain Traefik's
  [Buffering middleware](https://doc.traefik.io/traefik/middlewares/http/buffering/),
  which can cap a response size.
* **A monitored response that streams is buffered too**, and so arrives at the
  client when it finishes rather than as it is produced. That is inherent to
  rewriting. Keep streaming endpoints — Server-Sent Events, long-poll, chunked
  progress — out of `monitoring.types`, and they pass straight through.
* **Under Yaegi v0, Traefik does not call the plugin's `Flush`.** Yaegi v0
  hands compiled code a wrapper satisfying only `http.ResponseWriter`, so
  Traefik cannot flush through the plugin. A forwarded body still leaves as
  `net/http`'s own response buffer fills, so a long stream keeps moving, but a
  stream under about 2 kB in total arrives at the end. Under Yaegi v2, Traefik
  calls it: a forwarded stream arrives as the backend flushes it, and a
  rewritten response sends its status and headers at once and its body when
  the rewrite is done.
* **Under Yaegi v2, a request can put about 47 MiB through its rewrites.**
  Yaegi v2 limits the CPU time of each request to 100 million steps, and counts
  2 steps for each byte a regular expression reads. Every rewrite reads the
  whole decoded body, so with one rule a body over 47.68 MiB (50,000,000 bytes)
  cannot be rewritten, with two rules about half that, and so on. The client
  then gets an empty reply, and Traefik logs `Panic in a goroutine of the
  plugin` at ERROR, at most once a minute. Traefik has no setting for this
  limit. Yaegi v0 has none.

## Development

```bash
make          # lint and test
make test     # go test -v -cover ./...
make lint     # golangci-lint run
make yaegi_test
```

`yaegi test` resolves imports through `GOPATH` rather than the module cache, so
the checkout has to sit at its own module path for that target to find the
plugin's own packages:

```bash
mkdir -p "$GOPATH/src/github.com/kelnei"
ln -s "$PWD" "$GOPATH/src/github.com/kelnei/rewrite-body"
```

CI runs the whole set on every Go release upstream still supports, compiled and
under Yaegi.

### Traefik interprets this plugin, so its Go is not the Go you build with

Traefik does not compile plugins. By default it runs them through
[Yaegi](https://github.com/traefik/yaegi) v0, and Traefik 3.7.18 and later, 3.8
included, pin `yaegi v0.16.3`. Two consequences the compiler and `go test` will
let you walk straight into:

**The standard library is frozen at Go 1.22.** Yaegi resolves stdlib names
through symbol tables generated at its own release. The newest tables in
v0.16.3 are `go1_22_*`, and it uses them under every later Go. Anything added to
the standard library after that does not exist at runtime, whatever `go.mod`
says. `httptest.NewRequestWithContext` (Go 1.23) is a worked example: it
compiles, `go test` passes, and then the interpreter rejects it.

```text
package httptest "net/http/httptest" has no symbol NewRequestWithContext
```

**Interfaces implemented here can be invisible to Traefik.** Yaegi hands
compiled code a wrapper satisfying the one interface it was asked for, so a type
assertion inside Traefik for a second interface fails even though the method is
right there. `ResponseWrapper.Flush` is the live case, described under
[Operating notes](#operating-notes).

`make yaegi_test` catches the first of these and runs in CI on every push. The
second shows up only against a running Traefik, so measure on the wire before
trusting a change to the response path.

None of this is what the `go` directive in `go.mod` controls. That is the
minimum toolchain, and it constrains the compiler and the linters; Yaegi caps
what the code may actually use.

Traefik 3.8 can also run plugins on Yaegi v2, an experimental runtime that an
operator turns on with `experimental.defaultRuntimeVersion: v2`. The plugin
works under it, verified against Traefik 3.8.1, and neither consequence above
holds there: Yaegi v2 accepts `httptest.NewRequestWithContext`, and Traefik
calls `ResponseWrapper.Flush`. It limits the CPU time of each request instead,
which caps how large a body a rewrite can take; see
[Operating notes](#operating-notes). `.traefik.yml` does not ask for Yaegi v2,
so the plugin runs where the operator puts it, and code here still has to work
under Yaegi v0. `yaegi test` does not exist in Yaegi v2, so CI tests under v0
only.

## Licence and credits

Licensed under the Apache License, Version 2.0 — see [`LICENCE`](LICENCE).

This product includes software developed by
[packruler](https://github.com/packruler/rewrite-body), which is itself a fork
of Traefik's [plugin-rewritebody](https://github.com/traefik/plugin-rewritebody).
[`NOTICE`](NOTICE) carries the attribution the licence requires, along with an
itemised list of every modification made in this fork.
