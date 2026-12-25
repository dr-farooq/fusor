package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/dr-farooq/fusor"
	"github.com/dr-farooq/fusor/internal/ops"
)

// A minimal Model Context Protocol server: JSON-RPC 2.0, one message per line.

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcReply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type obj = map[string]any

type tool struct {
	name, title, desc string
	props             obj
	required          []string
	call              func(context.Context, json.RawMessage) (any, string, error)
}

func str(d string) obj { return obj{"type": "string", "description": d} }
func integer(d string, lo, hi int) obj {
	return obj{"type": "integer", "description": d, "minimum": lo, "maximum": hi}
}

func with(base obj, extra obj) obj {
	out := obj{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

var positionProps = obj{
	"fen":     str(`Position in FEN. Omit for the starting position. In fusion chess a fused piece is written in parentheses, e.g. "(RB)".`),
	"moves":   str(`Moves to play first, space separated, SAN or UCI, e.g. "e4 e5 Nf3" or "e2e4 e7e5".`),
	"variant": obj{"type": "string", "enum": []string{"standard", "fusion"}, "description": "Rules. fusion: friendly pieces can merge, move as either, and split."},
}

// Caps keep one tool call from tying up a user's machine.
const (
	mcpMaxNodes = 20_000_000
	mcpMaxGames = 20_000
)

var searchProps = obj{
	"nodes": integer("Search effort. Default 1000000, well under a second.", 1000, mcpMaxNodes),
	"lines": integer("How many candidate moves to return.", 1, 10),
}

func decode[T any](raw json.RawMessage) (v T, err error) {
	if len(raw) > 0 {
		err = json.Unmarshal(raw, &v)
	}
	return
}

func done[T texter](r T, err error) (any, string, error) {
	if err != nil {
		return nil, "", err
	}
	return r, r.Text(), nil
}

type searchArgs struct {
	ops.Position
	ops.Search
}

func (a *searchArgs) clamp() { a.Nodes = min(a.Nodes, mcpMaxNodes); a.Lines = min(a.Lines, 10) }

var tools = []tool{
	{"explain_position", "Explain a chess position",
		"Best first call for any question about a chess position. Returns whose move it is, check/mate/draw status, material, all checks and captures, undefended pieces, and the engine's best lines.",
		with(positionProps, searchProps), nil,
		func(ctx context.Context, raw json.RawMessage) (any, string, error) {
			a, err := decode[searchArgs](raw)
			if err != nil {
				return nil, "", err
			}
			a.clamp()
			return done(ops.Explain(ctx, a.Position, a.Search))
		}},
	{"legal_moves", "List legal moves",
		"List every legal move in a position, in SAN and UCI, optionally from one square.",
		with(positionProps, obj{"from": str(`Only moves from this square, e.g. "e2".`)}), nil,
		func(_ context.Context, raw json.RawMessage) (any, string, error) {
			a, err := decode[struct {
				ops.Position
				From string `json:"from"`
			}](raw)
			if err != nil {
				return nil, "", err
			}
			return done(ops.Legal(a.Position, a.From))
		}},
	{"play_moves", "Play moves",
		"Validate and play moves from a position. Returns the resulting board, FEN and game status, or which move is illegal.",
		positionProps, []string{"moves"},
		func(_ context.Context, raw json.RawMessage) (any, string, error) {
			a, err := decode[ops.Position](raw)
			if err != nil {
				return nil, "", err
			}
			return done(ops.Play(a))
		}},
	{"best_move", "Find the best move",
		"Search for the best move and its continuation. Scores are for the side to move.",
		with(positionProps, searchProps), nil,
		func(ctx context.Context, raw json.RawMessage) (any, string, error) {
			a, err := decode[searchArgs](raw)
			if err != nil {
				return nil, "", err
			}
			a.clamp()
			return done(ops.Best(ctx, a.Position, a.Search))
		}},
	{"analyze_game", "Analyze a whole game",
		"Grade every move of a game: blunders, missed wins, the turning point, and what should have been played. Give a PGN, or name a famous game from the library.",
		obj{
			"pgn":   str("The game in PGN."),
			"game":  str(`A library game by slug or search words, e.g. "morphy opera". Use famous_games to browse.`),
			"nodes": integer("Search effort per position. Default 200000.", 1000, 2_000_000),
		}, nil,
		func(ctx context.Context, raw json.RawMessage) (any, string, error) {
			a, err := decode[struct {
				PGN   string `json:"pgn"`
				Game  string `json:"game"`
				Nodes uint64 `json:"nodes"`
			}](raw)
			if err != nil {
				return nil, "", err
			}
			if a.PGN == "" && a.Game == "" {
				return nil, "", errors.New("give pgn or game")
			}
			r, err := ops.Analyze(ctx, a.PGN, a.Game, min(a.Nodes, 2_000_000))
			if err != nil {
				return nil, "", err
			}
			return nil, r.Text(), nil // the full per-move JSON would flood the context
		}},
	{"simulate_games", "Simulate many games",
		"Play many engine or random games in parallel and return win/draw/loss rates with a 95% margin, game length, endings and, for fusion, how each fused piece fared. Good for testing rules, positions and handicaps.",
		obj{
			"variant": positionProps["variant"],
			"fen":     positionProps["fen"],
			"games":   integer("Number of games. Default 200.", 1, mcpMaxGames),
			"seed":    integer("Same seed, same result.", 0, 1<<31-1),
			"nodes":   integer("Search nodes per move for both sides. 0 plays random moves. Default 1000.", 0, 100_000),
		}, nil,
		func(ctx context.Context, raw json.RawMessage) (any, string, error) {
			a := struct {
				Variant string `json:"variant"`
				FEN     string `json:"fen"`
				Games   int    `json:"games"`
				Seed    uint64 `json:"seed"`
				Nodes   uint64 `json:"nodes"`
			}{Games: 200, Seed: 1, Nodes: 1000}
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &a); err != nil {
					return nil, "", err
				}
			}
			v, err := fusor.ParseVariant(a.Variant)
			if err != nil {
				return nil, "", err
			}
			n := min(a.Nodes, 100_000)
			r, err := fusor.Simulate(ctx, fusor.SimOptions{Variant: v, FEN: a.FEN, Games: min(a.Games, mcpMaxGames), Seed: a.Seed,
				White: fusor.Player{Nodes: n}, Black: fusor.Player{Nodes: n}, Random: n == 0})
			if err != nil {
				return nil, "", err
			}
			return r, ops.SimText(r), nil
		}},
	{"famous_games", "Search famous games",
		"Search the built-in library of famous chess games by player, name, year or event. A single match returns the full PGN.",
		obj{"query": str(`Search words, e.g. "kasparov topalov 1999".`)}, []string{"query"},
		func(_ context.Context, raw json.RawMessage) (any, string, error) {
			a, err := decode[struct {
				Query string `json:"query"`
			}](raw)
			if err != nil {
				return nil, "", err
			}
			return done(ops.Games(a.Query))
		}},
}

func serveMCP(ctx context.Context, in io.Reader, out io.Writer) error {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	r := bufio.NewReader(in)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 1 {
			if rep := handleMCP(ctx, line); rep != nil {
				if err := enc.Encode(rep); err != nil {
					return err
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func handleMCP(ctx context.Context, line []byte) *rpcReply {
	var q rpcRequest
	if err := json.Unmarshal(line, &q); err != nil {
		return &rpcReply{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "parse error"}}
	}
	if len(q.ID) == 0 {
		return nil // notification
	}
	rep := &rpcReply{JSONRPC: "2.0", ID: q.ID}
	switch q.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(q.Params, &p)
		// These revisions are identical for the features used here.
		switch p.ProtocolVersion {
		case "2024-11-05", "2025-03-26", "2025-06-18":
		default:
			p.ProtocolVersion = "2025-06-18"
		}
		rep.Result = obj{
			"protocolVersion": p.ProtocolVersion,
			"capabilities":    obj{"tools": obj{}},
			"serverInfo":      obj{"name": "fusor", "title": "Fusor chess engine", "version": version()},
			"instructions":    "Chess rules, analysis and simulation for ordinary chess and fusion chess. Start with explain_position for questions about a position. Never guess legality or evaluations; call a tool.",
		}
	case "ping":
		rep.Result = obj{}
	case "tools/list":
		var list []obj
		for _, t := range tools {
			schema := obj{"type": "object", "properties": t.props}
			if len(t.required) > 0 {
				schema["required"] = t.required
			}
			list = append(list, obj{"name": t.name, "title": t.title, "description": t.desc, "inputSchema": schema,
				"annotations": obj{"readOnlyHint": true, "openWorldHint": false}})
		}
		rep.Result = obj{"tools": list}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(q.Params, &p); err != nil {
			rep.Error = &rpcError{-32602, err.Error()}
			return rep
		}
		for _, t := range tools {
			if t.name != p.Name {
				continue
			}
			data, text, err := t.call(ctx, p.Arguments)
			if err != nil {
				// Tool errors go back to the model, which can correct itself.
				rep.Result = obj{"isError": true, "content": []obj{{"type": "text", "text": err.Error()}}}
				return rep
			}
			res := obj{"content": []obj{{"type": "text", "text": text}}}
			if data != nil {
				res["structuredContent"] = data
			}
			rep.Result = res
			return rep
		}
		rep.Error = &rpcError{-32602, fmt.Sprintf("unknown tool %q", p.Name)}
	default:
		rep.Error = &rpcError{-32601, "method not found: " + q.Method}
	}
	return rep
}
