package fusor

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
)

// AnalyzeOptions controls game analysis. The zero value is a good default.
type AnalyzeOptions struct {
	Nodes   uint64 // per position; default 200,000
	Workers int    // default: all CPUs
}

// Judgment grades a move by how much expected score it gave away.
type Judgment string

const (
	Good       Judgment = ""
	Inaccuracy Judgment = "inaccuracy" // 10 points of win% or more
	Mistake    Judgment = "mistake"    // 20 or more
	Blunder    Judgment = "blunder"    // 30 or more
)

// MoveReport is the analysis of one played move. Win percentages are from the
// mover's point of view.
type MoveReport struct {
	Ply      int      `json:"ply"`
	Number   int      `json:"number"`
	Color    string   `json:"color"`
	FEN      string   `json:"fen"` // before the move
	Played   string   `json:"played"`
	Best     string   `json:"best"`
	BestLine string   `json:"best_line"`
	Before   Score    `json:"before"` // with best play
	After    Score    `json:"after"`  // after the played move
	WinBest  float64  `json:"win_best"`
	WinAfter float64  `json:"win_after"`
	Loss     float64  `json:"loss"`
	Judgment Judgment `json:"judgment,omitempty"`
}

// GameReport is the analysis of a whole game.
type GameReport struct {
	Moves []MoveReport `json:"moves"`
	// WhiteWin is White's win% before each move and at the end.
	WhiteWin []float64 `json:"white_win"`
	// TurningPoint indexes the loser's costliest move from a position that was
	// still holdable, or -1.
	TurningPoint int `json:"turning_point"`
	// MissedWins indexes moves that threw away a winning position.
	MissedWins []int `json:"missed_wins"`
}

// AnalyzeGame evaluates every position of g in parallel and grades each move.
// Results do not depend on the number of workers.
func AnalyzeGame(ctx context.Context, g *Game, o AnalyzeOptions) (*GameReport, error) {
	if o.Nodes == 0 {
		o.Nodes = 200_000
	}
	if o.Workers <= 0 {
		o.Workers = runtime.GOMAXPROCS(0)
	}
	n := len(g.Moves)
	boards := make([]*Board, n+1)
	b := g.Board()
	for i := range boards {
		boards[i] = b.Copy()
		if i < n {
			b.push(g.Moves[i])
		}
	}
	lines := make([]Line, n+1)
	var next atomic.Int64
	var wg sync.WaitGroup
	for w := 0; w < min(o.Workers, n+1); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e := NewEngine(4)
			for {
				i := int(next.Add(1)) - 1
				if i > n || ctx.Err() != nil {
					return
				}
				e.Reset()
				if out, over := boards[i].Outcome(); over {
					if !out.Draw {
						lines[i].Score = Score{-10000, -1}
					}
				} else {
					lines[i] = e.Search(ctx, boards[i], Limits{Nodes: o.Nodes})[0]
				}
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	r := &GameReport{TurningPoint: -1, MissedWins: []int{}}
	for i, m := range g.Moves {
		bd, l := boards[i], lines[i]
		after := lines[i+1].Score.Neg()
		mr := MoveReport{
			Ply: i, Number: bd.FullmoveNumber(), Color: bd.Turn().String(), FEN: bd.FEN(),
			Played: bd.SAN(m), Before: l.Score, After: after,
			WinBest: l.Score.WinPercent(), WinAfter: after.WinPercent(),
		}
		if len(l.Moves) > 0 {
			mr.Best = bd.SAN(l.Moves[0])
			mr.BestLine = bd.VariationSAN(l.Moves[:min(len(l.Moves), 8)])
		}
		if len(l.Moves) > 0 && l.Moves[0] != m {
			mr.Loss = max(0, mr.WinBest-mr.WinAfter)
		}
		switch {
		case mr.Loss >= 30:
			mr.Judgment = Blunder
		case mr.Loss >= 20:
			mr.Judgment = Mistake
		case mr.Loss >= 10:
			mr.Judgment = Inaccuracy
		}
		r.Moves = append(r.Moves, mr)
		r.WhiteWin = append(r.WhiteWin, whitePOV(mr.WinBest, bd.Turn()))
		if mr.WinBest >= 85 && mr.WinAfter <= 65 && mr.Loss > 0 {
			r.MissedWins = append(r.MissedWins, i)
		}
	}
	r.WhiteWin = append(r.WhiteWin, whitePOV(lines[n].Score.WinPercent(), boards[n].Turn()))

	loser := ""
	switch g.Tag("Result") {
	case "1-0":
		loser = "black"
	case "0-1":
		loser = "white"
	}
	for i, m := range r.Moves {
		if m.Color == loser && m.WinBest >= 35 && m.Loss >= 10 &&
			(r.TurningPoint < 0 || m.Loss > r.Moves[r.TurningPoint].Loss) {
			r.TurningPoint = i
		}
	}
	return r, nil
}

func whitePOV(w float64, c Color) float64 {
	if c == Black {
		return 100 - w
	}
	return w
}
