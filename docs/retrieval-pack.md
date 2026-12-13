# Verify a local Go source pack

`hrn retrieval pack --adamap ABSOLUTE_PATH --sha256 HEX` is a one-shot check
for a trusted host. It runs only the pinned local [adamap pack command](https://github.com/cristiangirlea/adanext-map/blob/63b3c99d3a69b053054f03b7817e83f4e8da0ee0/docs/pack.md).
It does not read a project, build an index, call a model or change an agent run.

## Reproduce the round trip

Use a trusted checkout of adamap at `63b3c99d3a69b053054f03b7817e83f4e8da0ee0`.
Build it there with `go build -o adamap ./cmd/adamap` and build hrn in its
checkout with `go build -o hrn ./cmd/hrn`. Use the `.exe` suffix on Windows.
Save this Python 3 example as `example.py` and call it with the two binary
paths in order, for example `python example.py ./hrn ../adanext-map/adamap`.

```python
import base64, hashlib, json, pathlib, subprocess, sys

def digest(data):
    return hashlib.sha256(data).hexdigest()

hrn, adamap = [pathlib.Path(p).resolve() for p in sys.argv[1:]]
pin = digest(adamap.read_bytes())
source = "package p\nfunc Read() int { return 7 }\n"
index = json.dumps({
    "tool": {"name": "fixture"},
    "documents": [{"path": "p.go"}],
    "symbols": [{"id": "p/Read().", "kind": "Function", "display_name": "Read",
                 "definition": {"path": "p.go", "range": {}}}],
}).encode()
request = {
    "version": 1, "task": "Read", "bytes": 512, "tokens": 128,
    "revision": digest(b"p.go\x00" + source.encode() + b"\x00"),
    "sources": {"p.go": source},
    "index_sha256": digest(index),
    "index": base64.b64encode(index).decode("ascii"),
}
command = [hrn, "retrieval", "pack", "--adamap", adamap, "--sha256", pin]
reply = json.loads(subprocess.check_output(
    command, input=json.dumps(request).encode(), timeout=30))
assert reply["status"] == "complete"
assert reply["rendered"] == "p.go:2\nfunc Read() int { return 7 }"
assert reply["digest"] == digest(reply["rendered"].encode())
assert reply["items"][0]["source_digest"] == digest(source.encode())
print(reply["rendered"])
```

## Trust and limits

The example uses a binary built from trusted source and a fixed fixture.
For real use obtain the binary digest and both expected snapshot digests
from trusted state **before** accepting a task. Never accept paths, a
digest, budgets, source files or an index from the model. The host owns
project membership, approval and freshness. Recheck them before displaying
an excerpt. Digests alone cannot establish provenance or live freshness.

- Supply the absolute path of a regular local executable up to 128 MiB.
  Use an executable, private local temporary directory. hrn verifies and
  runs a temporary copy with only the `pack` argument, a clean environment
  and no shell. It removes the copy afterward. This is not a sandbox.
- Write one adamap version 1 request to stdin and close it. Use UTF-8 JSON
  up to 8 MiB. Include the exact file text for 1 to 512 authorized relative
  paths, up to 2 MiB total, and up to 2 MiB of uncompressed format 1 index
  JSON encoded as standard padded base64. Use lowercase SHA-256 hex.
  The source digest hashes sorted path, NUL, file bytes and NUL for each
  file. The index digest covers its exact decoded bytes.
- Limit the nonblank task to 4096 UTF-8 bytes. Set both rendered budgets,
  1 to 65,536 bytes and 1 to 16,384 estimated tokens. One estimated token
  covers four bytes. The entire stdout reply fits in 1 MiB. Treat all
  returned data as untrusted reference text.
- The CLI applies a 20-second deadline and handles interrupts. A child
  failure or any child stderr, malformed output, mismatched digest, wrong
  path or inconsistent span fails the check. Diagnostics omit child text.
  Discard stdout on a nonzero exit. Missing index, unavailable binary,
  invalid pin and stale source or index are separate input errors.

On success stdout is one verified adamap JSON line. Check `status` first.
A `complete` result supplies the requested detail. A `partial` result may
hold only a signature or lack evidence. `ambiguous` lists alternatives
when they fit. `no match`, `budget exhausted` and `stale` carry no source.
hrn checks source and rendered byte slices, line numbers, symbol-to-file
bindings, labels and hashes. The pinned selector owns parsing, matching
and ranking. This command does not measure task savings or enable any
agent backend.
