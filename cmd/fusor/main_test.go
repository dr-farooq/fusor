package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/dr-farooq/fusor/games"
)

func cli(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := run(context.Background(), args, strings.NewReader(stdin), &out)
	return out.String(), err
}

func TestCommandsEmitJSON(t *testing.T) {
	for _, args := range [][]string{
		{"legal", "--json"},
		{"move", "e4", "e5", "--json"},
		{"explain", "--json", "--nodes", "5000", "--moves", "1. e4 e5 2. Nf3"},
		{"best", "--json", "--depth", "3", "--variant", "fusion"},
		{"simulate", "--json", "--games", "4", "--nodes", "0", "--variant", "fusion"},
		{"games", "opera", "--json"},
		{"perft", "--json", "--depth", "3"},
		{"version", "--json"},
	} {
		out, err := cli(t, "", args...)
		if err != nil || !json.Valid([]byte(out)) {
			t.Errorf("%v: %v %.80s", args, err, out)
		}
	}
	if _, err := cli(t, "", "move", "e4", "e4"); err == nil {
		t.Error("illegal move accepted")
	}
	if _, err := cli(t, "", "legal", "oops"); err == nil {
		t.Error("stray argument accepted")
	}
}

func TestPerSecond(t *testing.T) {
	if got := perSecond(10, 0); got != 0 {
		t.Errorf("perSecond(10, 0) = %v", got)
	}
	if got := perSecond(10, 2); got != 5 {
		t.Errorf("perSecond(10, 2) = %v", got)
	}
}

func TestMCP(t *testing.T) {
	in := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"play_moves","arguments":{"moves":"e4 Ke7"}}}
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"explain_position","arguments":{"moves":"e4","nodes":2000}}}
{"jsonrpc":"2.0","id":5,"method":"nope"}
not json
`
	out, err := cli(t, in, "mcp")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 6 {
		t.Fatalf("%d replies, want 6:\n%s", len(lines), out)
	}
	for i, want := range []string{`"serverInfo"`, `"explain_position"`, `"isError":true`, `"structuredContent"`, `-32601`, `-32700`} {
		if !strings.Contains(lines[i], want) {
			t.Errorf("reply %d lacks %s: %.200s", i, want, lines[i])
		}
	}
}

func TestUCI(t *testing.T) {
	out, err := cli(t, "uci\nisready\nposition startpos moves f2f3 e7e5 g2g4\ngo depth 3\n", "uci")
	if err != nil || !strings.Contains(out, "uciok") || !strings.Contains(out, "bestmove d8h4") {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestLibrary(t *testing.T) {
	all, err := games.All()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) < 200 {
		t.Errorf("only %d games", len(all))
	}
	seen := map[string]bool{}
	for _, g := range all {
		if g.Slug == "" || seen[g.Slug] || len(g.Game.Moves) < 10 {
			t.Errorf("bad entry %+v", g)
		}
		seen[g.Slug] = true
		// A recorded checkmate must agree with the result.
		if e := g.Game.End(); e.IsCheckmate() && e.Result() != g.Result {
			t.Errorf("%s: %s but recorded %s", g.Slug, e.Result(), g.Result)
		}
	}
}
