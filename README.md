# fusor

A fast chess library, simulator and engine in Go, for ordinary chess and for
**fusion chess**, where friendly pieces merge, move as either, and split apart.

- **Familiar.** The API follows python-chess: `PushSAN`, `LegalMoves`, `IsCheckmate`, `FEN`.
- **Fast.** Over 200 million positions per second on one thread, in both variants.
- **Small.** No dependencies. The command-line tool is one file of about 3 MB.
- **Made for AI agents.** JSON output on every command and a built-in MCP server.
- **MIT licensed.**

Fusion chess is played at [fusorchess.com](https://www.fusorchess.com). Full
documentation: [fusorchess.com/engine](https://www.fusorchess.com/engine).

## Install

```sh
go install github.com/dr-farooq/fusor/cmd/fusor@latest   # command-line tool
go get github.com/dr-farooq/fusor                        # library
```

## Library

```go
board := fusor.NewBoard()
board.PushSAN("e4")
board.PushSAN("e5")
board.PushSAN("Qh5")
board.PushSAN("Nc6")
board.PushSAN("Bc4")
board.PushSAN("Nf6")
board.PushSAN("Qxf7#")

board.IsCheckmate() // true
board.Result()      // "1-0"
board.FEN()         // "r1bqkb1r/pppp1Qpp/2n2n2/4p3/2B1P3/8/PPPP1PPP/RNB1K1NR b KQkq - 0 4"
```

Coming from python-chess:

| python-chess | fusor |
| --- | --- |
| `chess.Board()` | `fusor.NewBoard()` |
| `chess.Board(fen)` | `fusor.ParseFEN(fen)` |
| `board.legal_moves` | `board.LegalMoves()` |
| `board.push_san("e4")` | `board.PushSAN("e4")` |
| `board.push_uci("e2e4")` | `board.PushUCI("e2e4")` |
| `board.pop()` | `board.Pop()` |
| `board.san(move)` | `board.SAN(move)` |
| `board.is_check()` | `board.IsCheck()` |
| `board.is_checkmate()` | `board.IsCheckmate()` |
| `board.outcome()` | `board.Outcome()` |
| `board.piece_at(square)` | `board.PieceAt(square)` |
| `board.fen()` | `board.FEN()` |
| `chess.pgn.read_game(f)` | `fusor.NewPGNReader(f).Next()` |

It also has a search engine, so there is nothing else to install:

```go
engine := fusor.NewEngine(64) // MB of hash
move := engine.BestMove(board, fusor.Limits{Nodes: 1_000_000})
```

## Fusion chess

```go
board := fusor.NewFusionBoard()
board.PushSAN("N&d2")    // the knight on b1 fuses with the pawn on d2
board.PushSAN("e5")
board.PushSAN("NPd2d4")  // the fused piece moves, here as a pawn
```

- Moving onto your own piece fuses the two. A piece holds at most three parts, and
  the king never fuses.
- A fused piece moves, captures and gives check as any of its parts.
- Any of its parts can leave and the rest stay behind.

In FEN a fused piece is written in parentheses: `(RB)` for white, `(rb)` for
black. In SAN `&` means "fuses with", and a fused piece's move names the parts that
travel and the square they leave: `RBa1xd4`, or `Ra1d4` to send only the rook. In
UCI a split names the parts that leave: `a1d4/r`.

## Command line

```console
$ fusor explain --moves "e4 e5 Qh5 Nc6 Bc4 Nf6"
$ fusor legal --fen "4k3/8/8/8/8/8/8/(RB)3K3 w - - 0 1" --json
$ fusor best --moves "e4 c5" --nodes 5000000 --lines 3
$ fusor analyze --game chigorin-steinitz-1892-game-23
$ fusor analyze game.pgn
$ fusor simulate --variant fusion --games 1000 --seed 42
$ fusor games kasparov
```

`explain` answers most questions about a position in one call. Simulations with the
same seed and settings give the same result on any machine, whatever the number of
CPUs. `fusor uci` runs the engine inside chess programs that speak UCI.

## Use it from an AI agent

```sh
claude mcp add fusor -- fusor mcp
```

Any other MCP client:

```json
{ "mcpServers": { "fusor": { "command": "fusor", "args": ["mcp"] } } }
```

Tools: `explain_position`, `legal_moves`, `play_moves`, `best_move`,
`analyze_game`, `simulate_games`, `famous_games`.

## How it is tested

- Move generation matches published perft counts for six standard test positions.
- Fusion rules are checked against recorded games from the engine that runs
  fusorchess.com: every legal move, resulting position and game ending.
- Random games in both variants verify that FEN, SAN, UCI and undo round-trip.

```sh
go test ./...
go test -bench .
```

## Strength

The search is a compact alpha-beta engine, not a rival to Stockfish. In a 72-game
match at 50 ms a move it scored about level with Stockfish 19 limited to 2500 Elo.
That is a small sample at a fast time control, so read it as a rough guide.

## Famous games

`fusor games` searches a built-in library of famous games from 1851 to 2024.
[fusorchess.com/engine/games](https://www.fusorchess.com/engine/games) shows what
was missed in each. Stockfish confirms every miss shown there.
To rebuild that data, see `internal/gamelab`.

## Contributing

Issues and pull requests are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md).
