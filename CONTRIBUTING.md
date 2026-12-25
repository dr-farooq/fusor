# Contributing

Thanks for helping. For anything larger than a fix, open an issue first so we can
agree on the shape.

- `gofmt`, `go vet ./...` and `go test ./...` must pass.
- No dependencies outside the standard library.
- Do not copy code from GPL projects such as python-chess or Stockfish. fusor is MIT.
- A change to move generation should not lower `go test -bench Perft`.
- Fusion rules follow fusorchess.com. `TestLiveParity` is the reference.

`magics.go` is generated: `go run ./internal/genmagic > magics.go`.
