# jsref

This directory contains the development-only differential harness against
`http-cache-semantics` v4.2.0. It is intentionally not imported by the Go module
and is not required at runtime.

Run it directly:

```sh
node tools/jsref/index.js testdata/differential/fixtures.json
```
