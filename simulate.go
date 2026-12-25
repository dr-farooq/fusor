package fusor

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// Player describes a simulated player.
type Player struct {
	// Nodes per move. 0 plays uniformly random legal moves.
	Nodes uint64
}

// SimOptions configures Simulate. The zero value plays 100 standard games.
type SimOptions struct {
	Variant      Variant
	Games        int    // default 100
	Seed         uint64 // same seed and options, same result on any machine
	White, Black Player // default 1,000 nodes a move each, unless Random is set
	Random       bool   // both sides play random moves
	OpeningPlies int    // random opening moves for variety; default 6, -1 for none
	MaxPlies     int    // adjudged a draw after this many; default 400
	FEN          string // starting position; default the normal one
	Workers      int    // default: all CPUs
	// OnGame, when set, receives each finished game, in no fixed order. Calls
	// are serialized.
	OnGame func(index int, g *Game)
}

// FusedStat describes how one kind of fused piece fared.
type FusedStat struct {
	Parts string `json:"parts"`
	// Games counts sides that owned this piece for at least one turn.
	Games int `json:"games"`
	// Score is the owner's average result, 0 to 1. This is correlation: a side
	// that is already winning has more time to build stacks.
	Score float64 `json:"score"`
}

// SimResult summarises a simulation.
type SimResult struct {
	Variant    string         `json:"variant"`
	Games      int            `json:"games"`
	Seed       uint64         `json:"seed"`
	WhiteWins  int            `json:"white_wins"`
	Draws      int            `json:"draws"`
	BlackWins  int            `json:"black_wins"`
	WhiteScore float64        `json:"white_score"` // 0..1, draws count half
	Margin     float64        `json:"margin_95"`   // +- on WhiteScore, 95% confidence
	MeanPlies  float64        `json:"mean_plies"`
	Endings    map[string]int `json:"endings"`
	Fuses      float64        `json:"fuses_per_game,omitempty"`
	Splits     float64        `json:"splits_per_game,omitempty"`
	Fused      []FusedStat    `json:"fused_pieces,omitempty"`
	Seconds    float64        `json:"seconds"`
}

type simGame struct {
	out           Outcome
	capped        bool
	plies         int
	fuses, splits int
	owned         [2]map[Parts]bool
}

// Simulate plays many games in parallel and reports aggregate results.
func Simulate(ctx context.Context, o SimOptions) (*SimResult, error) {
	if o.Games <= 0 {
		o.Games = 100
	}
	if o.MaxPlies <= 0 {
		o.MaxPlies = 400
	}
	if o.OpeningPlies == 0 {
		o.OpeningPlies = 6
	}
	if o.Workers <= 0 {
		o.Workers = runtime.GOMAXPROCS(0)
	}
	if !o.Random && o.White.Nodes == 0 && o.Black.Nodes == 0 {
		o.White.Nodes, o.Black.Nodes = 1000, 1000
	}
	if o.Random {
		o.White.Nodes, o.Black.Nodes = 0, 0
	}
	if o.FEN == "" {
		o.FEN = StartingFEN
	}
	start, err := ParseFENVariant(o.FEN, o.Variant)
	if err != nil {
		return nil, err
	}
	if start.IsGameOver() {
		return nil, fmt.Errorf("%w: the game is already over", ErrInvalidFEN)
	}

	began := time.Now()
	games := make([]simGame, o.Games)
	var next atomic.Int64
	var wg sync.WaitGroup
	var mu sync.Mutex
	for w := 0; w < min(o.Workers, o.Games); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e := newEngineEntries(1 << 13)
			for {
				i := int(next.Add(1)) - 1
				if i >= o.Games || ctx.Err() != nil {
					return
				}
				b := start.Copy()
				games[i] = playOne(ctx, e, b, &o, rand.New(rand.NewPCG(o.Seed, uint64(i))))
				if o.OnGame != nil && ctx.Err() == nil {
					g := NewGame(b)
					if games[i].capped {
						g.SetTag("Result", "1/2-1/2")
					}
					mu.Lock()
					o.OnGame(i, g)
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	r := &SimResult{Variant: o.Variant.String(), Games: o.Games, Seed: o.Seed, Endings: map[string]int{}}
	stats := map[Parts]*FusedStat{}
	var sum, sq float64
	for _, g := range games {
		s := 0.5
		switch {
		case g.out.Draw || g.capped:
			r.Draws++
		case g.out.Winner == White:
			r.WhiteWins++
			s = 1
		default:
			r.BlackWins++
			s = 0
		}
		sum += s
		sq += s * s
		end := string(g.out.Termination)
		if g.capped {
			end = "move limit"
		}
		r.Endings[end]++
		r.MeanPlies += float64(g.plies)
		r.Fuses += float64(g.fuses)
		r.Splits += float64(g.splits)
		for c, owned := range g.owned {
			for p := range owned {
				st := stats[p]
				if st == nil {
					st = &FusedStat{Parts: p.String()}
					stats[p] = st
				}
				st.Games++
				if c == 0 {
					st.Score += s
				} else {
					st.Score += 1 - s
				}
			}
		}
	}
	n := float64(o.Games)
	r.WhiteScore = sum / n
	r.Margin = 1.96 * math.Sqrt(max(0, sq/n-r.WhiteScore*r.WhiteScore)/n)
	r.MeanPlies /= n
	r.Fuses /= n
	r.Splits /= n
	for _, st := range stats {
		st.Score /= float64(st.Games)
		r.Fused = append(r.Fused, *st)
	}
	sort.Slice(r.Fused, func(i, j int) bool {
		a, b := r.Fused[i], r.Fused[j]
		return a.Games > b.Games || a.Games == b.Games && a.Parts < b.Parts
	})
	r.Seconds = time.Since(began).Seconds()
	return r, nil
}

func playOne(ctx context.Context, e *Engine, b *Board, o *SimOptions, rng *rand.Rand) (g simGame) {
	e.Reset()
	g.owned = [2]map[Parts]bool{{}, {}}
	first := len(b.stack)
	buf := make([]Move, 0, 256)
	for ctx.Err() == nil {
		g.plies = len(b.stack) - first
		var over bool
		if g.out, over = b.Outcome(); over {
			return
		}
		if g.plies >= o.MaxPlies {
			g.capped = true
			return
		}
		nodes := [2]uint64{o.White.Nodes, o.Black.Nodes}[b.pos.turn]
		var m Move
		if nodes == 0 || g.plies < o.OpeningPlies {
			buf = b.AppendLegalMoves(buf[:0])
			m = buf[rng.IntN(len(buf))]
		} else {
			m = e.BestMove(b, Limits{Nodes: nodes})
		}
		if b.IsFuse(m) {
			g.fuses++
		}
		if m.IsSplit() {
			g.splits++
		}
		us := b.pos.turn
		b.push(m)
		if pc := b.pos.sq[m.To()]; pc.IsFused() {
			g.owned[us][pc.Parts()] = true
		}
	}
	return
}
