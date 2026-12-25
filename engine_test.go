package fusor

import (
	"context"
	"reflect"
	"testing"
)

func TestFindsMates(t *testing.T) {
	for _, c := range []struct {
		name, fen, best string
		mate            int
	}{
		{"back rank", "6k1/5ppp/8/8/8/8/5PPP/3R2K1 w - - 0 1", "Rd8#", 1},
		{"smothered", "r5rk/5p1p/5R2/4B3/8/8/7P/7K w - - 0 1", "Ra6+", 3},
		{"fused mate", "6k1/5ppp/8/8/8/8/5PPP/3(RB)2K1 w - - 0 1", "", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			b, err := ParseFEN(c.fen)
			if err != nil {
				t.Fatal(err)
			}
			l := NewEngine(4).Search(context.Background(), b, Limits{Depth: 9})[0]
			if l.Score.Mate != c.mate {
				t.Errorf("score %v, want mate in %d", l.Score, c.mate)
			}
			if got := b.SAN(l.Moves[0]); c.best != "" && got != c.best {
				t.Errorf("best %s, want %s", got, c.best)
			}
			if _, ok := ProveMate(b, c.mate, 0); !ok {
				t.Error("ProveMate disagrees")
			}
			line, ok := NewEngine(4).ProveMate(b, c.mate)
			if !ok || len(line) != 2*c.mate-1 {
				t.Errorf("Engine.ProveMate = %v, %v", line, ok)
			}
			if _, ok := ProveMate(b, c.mate-1, 0); ok {
				t.Error("ProveMate found a shorter mate")
			}
		})
	}
}

func TestEvaluateIsSymmetric(t *testing.T) {
	for _, c := range [][2]string{
		{"r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w - - 0 1", "r3k2r/pppbbppp/2n2q1P/1P2p3/3pn3/BN2PNP1/P1PPQPB1/R3K2R b - - 0 1"},
		{"4k3/8/3p4/8/8/2(RN)5/8/4K3 w - - 0 1", "4k3/8/2(rn)5/8/8/3P4/8/4K3 b - - 0 1"},
	} {
		a, _ := ParseFEN(c[0])
		b, _ := ParseFEN(c[1])
		if x, y := a.pos.evaluate(), b.pos.evaluate(); x != y {
			t.Errorf("%d != %d for %s", x, y, c[0])
		}
	}
}

func TestSimulateIsDeterministic(t *testing.T) {
	for _, v := range []Variant{Standard, Fusion} {
		o := SimOptions{Variant: v, Games: 12, Seed: 3, White: Player{Nodes: 300}, Black: Player{Nodes: 300}, Workers: 1}
		a, err := Simulate(context.Background(), o)
		if err != nil {
			t.Fatal(err)
		}
		o.Workers = 6
		b, _ := Simulate(context.Background(), o)
		a.Seconds, b.Seconds = 0, 0
		if !reflect.DeepEqual(a, b) {
			t.Errorf("%v: results depend on workers:\n%+v\n%+v", v, a, b)
		}
	}
}

func TestStrongerPlayerWins(t *testing.T) {
	r, err := Simulate(context.Background(), SimOptions{Games: 20, Seed: 1, White: Player{Nodes: 3000}, Black: Player{Nodes: 0}, MaxPlies: 200})
	if err != nil {
		t.Fatal(err)
	}
	if r.WhiteScore < 0.9 {
		t.Errorf("engine scored %.2f against random play", r.WhiteScore)
	}
}

func TestAnalyzeGame(t *testing.T) {
	g, err := ReadGame(`[Result "0-1"]

1. e4 e5 2. Nf3 Nc6 3. Bc4 Nd4 4. Nxe5 Qg5 5. Nxf7 Qxg2 6. Rf1 Qxe4+ 7. Be2 Nf3# 0-1`)
	if err != nil {
		t.Fatal(err)
	}
	r, err := AnalyzeGame(context.Background(), g, AnalyzeOptions{Nodes: 50000})
	if err != nil {
		t.Fatal(err)
	}
	if r.TurningPoint < 0 || len(r.WhiteWin) != len(g.Moves)+1 || r.WhiteWin[len(g.Moves)] != 0 {
		t.Errorf("turning point %d, final %v", r.TurningPoint, r.WhiteWin)
	}
}

func BenchmarkSearch(b *testing.B) {
	bd, _ := ParseFEN("r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1")
	e := NewEngine(16)
	var n uint64
	for b.Loop() {
		e.Reset()
		n += e.Search(context.Background(), bd, Limits{Nodes: 500000})[0].Nodes
	}
	b.ReportMetric(float64(n)/b.Elapsed().Seconds()/1e6, "Mnodes/s")
}
