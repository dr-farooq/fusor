package fusor

import (
	"errors"
	"strings"
	"testing"
)

// Published perft counts (chessprogramming.org).
var perftCases = []struct {
	name, fen string
	depth     int
	want      uint64
}{
	{"start", StartingFEN, 5, 4865609},
	{"kiwipete", "r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1", 4, 4085603},
	{"rook-ep", "8/2p5/3p4/KP5r/1R3p1k/8/4P1P1/8 w - - 0 1", 6, 11030083},
	{"promo", "r3k2r/Pppp1ppp/1b3nbN/nP6/BBP1P3/q4N2/Pp1P2PP/R2Q1RK1 w kq - 0 1", 5, 15833292},
	{"pos5", "rnbq1k1r/pp1Pbppp/2p5/8/2B5/8/PPP1NnPP/RNBQK2R w KQ - 1 8", 4, 2103487},
	{"pos6", "r4rk1/1pp1qppp/p1np1n2/2b1p1B1/2B1P1b1/P1NP1N2/1PP1QPPP/R4RK1 w - - 0 10", 4, 3894594},
}

func TestPerft(t *testing.T) {
	for _, c := range perftCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			b, err := ParseFEN(c.fen)
			if err != nil {
				t.Fatal(err)
			}
			if got := b.Perft(c.depth); got != c.want {
				t.Errorf("perft(%d) = %d, want %d", c.depth, got, c.want)
			}
		})
	}
}

// walk plays pseudo-random games and checks internal consistency at every ply.
func walk(t *testing.T, v Variant, games int) {
	seed := uint64(7)
	rnd := func(n int) int {
		seed = seed*6364136223846793005 + 1442695040888963407
		return int(seed >> 33 % uint64(n))
	}
	for g := 0; g < games; g++ {
		b := NewVariantBoard(v)
		for ply := 0; ply < 160; ply++ {
			c, err := ParseFENVariant(b.FEN(), v)
			if err != nil {
				t.Fatalf("own FEN rejected: %v", err)
			}
			c.pos.king = b.pos.king
			if c.pos != b.pos {
				t.Fatalf("incremental state differs from FEN state: %s", b.FEN())
			}
			if b.IsGameOver() {
				break
			}
			legal := b.LegalMoves()
			sans := map[string]bool{}
			for _, m := range legal {
				san := b.SAN(m)
				if sans[san] {
					t.Fatalf("duplicate SAN %s in %s", san, b.FEN())
				}
				sans[san] = true
				if x, err := b.ParseSAN(san); err != nil || x != m {
					t.Fatalf("SAN %s: got %v %v, want %v in %s", san, x, err, m, b.FEN())
				}
				if x, err := b.ParseUCI(m.String()); err != nil || x != m {
					t.Fatalf("UCI %s: got %v %v in %s", m, x, err, b.FEN())
				}
			}
			before := b.pos
			m := legal[rnd(len(legal))]
			b.push(m)
			b.Pop()
			if b.pos != before {
				t.Fatal("Pop did not restore the position")
			}
			b.push(m)
		}
	}
}

func TestRandomStandard(t *testing.T) { t.Parallel(); walk(t, Standard, 60) }
func TestRandomFusion(t *testing.T)   { t.Parallel(); walk(t, Fusion, 60) }

func TestFuseMoveSplit(t *testing.T) {
	b := NewFusionBoard()
	for _, s := range []string{"N&d2", "e5", "NPd2d4", "exd4"} {
		if _, err := b.PushSAN(s); err != nil {
			t.Fatal(err)
		}
	}
	b, err := ParseFEN("4k3/8/8/8/8/8/8/(RB)3K3 w - - 0 1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.PushUCI("a1d4/b"); err != nil {
		t.Fatal(err)
	}
	if got := b.BoardFEN(); got != "4k3/8/8/8/3B4/8/8/R3K3" {
		t.Errorf("after split: %s", got)
	}
}

// Only a double step the pawn itself could make allows en passant.
func TestFusedEnPassant(t *testing.T) {
	for _, c := range []struct{ name, fen, move, ep string }{
		{"forward from the start", "7k/8/8/8/3p4/8/4(RP)3/4K3 w - - 0 1", "e2e4", "e3"},
		{"backwards", "7k/8/8/3pR3/8/8/8/4K3 w - - 0 1", "e5e3", "-"},
		{"stack backwards", "7k/8/8/3p(RP)3/8/8/8/4K3 w - - 0 1", "e5e3", "-"},
		{"forward from elsewhere", "4k3/8/3(rp)4/4P3/8/8/8/4K3 b - - 0 1", "d6d4", "-"},
		{"black from the start", "4k3/3(rp)4/8/4P3/8/8/8/4K3 b - - 0 1", "d7d5", "d6"},
	} {
		b, err := ParseFEN(c.fen)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.PushUCI(c.move); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := b.EnPassant().String(); got != c.ep {
			t.Errorf("%s: en passant square %s, want %s", c.name, got, c.ep)
		}
		if _, err := ParseFENVariant(b.FEN(), b.Variant()); err != nil {
			t.Errorf("%s: own FEN rejected: %v", c.name, err)
		}
	}
}

func TestErrors(t *testing.T) {
	b := NewBoard()
	if _, err := b.PushSAN("Ke2"); !errors.Is(err, ErrIllegalMove) {
		t.Errorf("Ke2: %v", err)
	}
	if _, err := b.PushSAN("hello"); !errors.Is(err, ErrInvalidMove) {
		t.Errorf("hello: %v", err)
	}
	for _, f := range []string{"", "x", "8/8/8/8/8/8/8/8 w - - 0 1", strings.Replace(StartingFEN, "8", "9", 1),
		"(RB)3k3/8/8/8/8/8/8/4K3 w - - 0 1", "4k3/4R3/8/8/8/8/8/4K3 w - - 0 1"} {
		if _, err := ParseFENVariant(f, Standard); !errors.Is(err, ErrInvalidFEN) {
			t.Errorf("FEN %q accepted", f)
		}
	}
}

func TestOutcomes(t *testing.T) {
	b := NewBoard()
	for _, s := range strings.Fields("f3 e5 g4 Qh4#") {
		if _, err := b.PushSAN(s); err != nil {
			t.Fatal(err)
		}
	}
	if o, over := b.Outcome(); !over || o.Result() != "0-1" || !b.IsCheckmate() {
		t.Errorf("fool's mate: %+v", o)
	}
	b, _ = ParseFEN("7k/5Q2/6K1/8/8/8/8/8 b - - 0 1")
	if !b.IsStalemate() {
		t.Error("stalemate missed")
	}
	b = NewBoard()
	for i := 0; i < 2; i++ {
		for _, s := range strings.Fields("Nf3 Nf6 Ng1 Ng8") {
			b.PushSAN(s)
		}
	}
	if !b.IsRepetition(3) || !b.CanClaimDraw() || b.IsGameOver() {
		t.Error("threefold handling")
	}
}

func TestPGN(t *testing.T) {
	const pgn = `[Event "Test \"quoted\""]
[Result "1-0"]

1. e4 {a comment (with parens)} e5 2. Nf3 (2. f4 exf4 (2... d5)) Nc6 $1 3.Bb5 a6!? ; rest
4. O-O 1-0

[Event "Second"]

1. d4 *
`
	r := NewPGNReader(strings.NewReader(pgn))
	g, err := r.Next()
	if err != nil || len(g.Moves) != 7 {
		t.Errorf("%d moves, %v", len(g.Moves), err)
	}
	if g.Tag("Event") != `Test "quoted"` {
		t.Errorf("tag = %q", g.Tag("Event"))
	}
	again, err := ReadGame(g.String())
	if err != nil || len(again.Moves) != len(g.Moves) {
		t.Errorf("round trip: %v", err)
	}
	if g, err = r.Next(); err != nil || g.Tag("Event") != "Second" || len(g.Moves) != 1 {
		t.Errorf("second game: %v", err)
	}
}

func BenchmarkPerft5(b *testing.B) {
	bd := NewBoard()
	for b.Loop() {
		bd.Perft(5)
	}
	b.ReportMetric(4865609*float64(b.N)/b.Elapsed().Seconds()/1e6, "Mnodes/s")
}

func BenchmarkLegalMovesFusion(b *testing.B) {
	bd, _ := ParseFEN("r1b1kb1r/pp1(np)1p(rp)p/2n1p3/3p4/3P4/2N1(NB)3/PP2(QP)PPP/R3KB1R w KQkq - 0 1")
	buf := make([]Move, 0, 512)
	for b.Loop() {
		buf = bd.AppendLegalMoves(buf[:0])
	}
}
