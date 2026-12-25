# fusor

Chess library, engine, simulator and MCP server in Go. No dependencies.

- Root package `fusor`: rules (`position.go`, `movegen.go`), public API (`board.go`,
  `san.go`, `pgn.go`), engine (`eval.go`, `search.go`), `simulate.go`, `analyze.go`.
- `cmd/fusor`: CLI, MCP server (`mcp.go`), UCI (`uci.go`). Shared logic in `internal/ops`.
- `games`: embedded library of famous games.
- Check with `gofmt -l . && go vet ./... && go test ./...`.
- `position` is a comparable value; search copies it instead of undoing moves.
- Standard and fusion share one move generator entry point, `position.gen`.
