// Command gamelab builds the famous-games data. Stockfish scores every position,
// fusor proposes an improvement for each costly move, and a deeper Stockfish
// search must confirm it. It also looks for positions the loser would have won if
// pieces could merge.
//
//	go run ./internal/gamelab -in raw.pgn -stockfish /path/to/stockfish -pgn games/games.pgn -json games.json
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dr-farooq/fusor"
)

type stockfish struct {
	in  io.WriteCloser
	out *bufio.Scanner
}

func start(path string) *stockfish {
	c := exec.Command(path)
	in, err := c.StdinPipe()
	check(err)
	out, err := c.StdoutPipe()
	check(err)
	check(c.Start())
	s := &stockfish{in, bufio.NewScanner(out)}
	fmt.Fprintln(in, "setoption name Hash value 32\nisready")
	for s.out.Scan() && s.out.Text() != "readyok" {
	}
	return s
}

// eval returns the score for the side to move.
func (s *stockfish) eval(b *fusor.Board, nodes int) fusor.Score {
	if o, over := b.Outcome(); over {
		if o.Draw {
			return fusor.Score{}
		}
		return fusor.Score{CP: -10000, Mate: -1}
	}
	fmt.Fprintf(s.in, "ucinewgame\nposition fen %s\ngo nodes %d\n", b.FEN(), nodes)
	var sc fusor.Score
	for s.out.Scan() {
		f := strings.Fields(s.out.Text())
		if len(f) > 0 && f[0] == "bestmove" {
			return sc
		}
		for i := 0; i+2 < len(f); i++ {
			if f[i] == "score" {
				n, _ := strconv.Atoi(f[i+2])
				if f[i+1] == "mate" {
					sc = fusor.Score{CP: 10000, Mate: n}
					if n < 0 {
						sc.CP = -10000
					}
				} else {
					sc = fusor.Score{CP: n}
				}
			}
		}
	}
	log.Fatal("stockfish stopped")
	return sc
}

type moment struct {
	Kind     string  `json:"kind"` // "turning-point", "missed-win", "swing"
	Ply      int     `json:"ply"`
	Number   int     `json:"number"`
	Color    string  `json:"color"`
	FEN      string  `json:"fen"`
	Played   string  `json:"played"`
	Best     string  `json:"best"`
	Line     string  `json:"line"`
	WinBest  float64 `json:"winBest"` // Stockfish, mover's view
	WinAfter float64 `json:"winAfter"`
	Mate     int     `json:"mate,omitempty"` // proven mate the mover missed
}

type rescue struct {
	Ply     int      `json:"ply"`
	Number  int      `json:"number"`
	Color   string   `json:"color"`
	FEN     string   `json:"fen"`
	Mate    int      `json:"mate,omitempty"` // proven: every defence checked
	Win     float64  `json:"win,omitempty"`  // otherwise fusor's estimate in fusion chess
	Moves   []string `json:"moves"`
	UCI     []string `json:"uci"`
	Line    string   `json:"line"`
	Final   string   `json:"final"`
	RealWin float64  `json:"realWin"` // the same side's chances in ordinary chess, per Stockfish
}

type record struct {
	Slug    string    `json:"slug"`
	Name    string    `json:"name,omitempty"`
	White   string    `json:"white"`
	Black   string    `json:"black"`
	Event   string    `json:"event"`
	Round   string    `json:"round,omitempty"`
	Date    string    `json:"date"`
	Result  string    `json:"result"`
	SAN     []string  `json:"san"`
	UCI     []string  `json:"uci"`
	Win     []float64 `json:"win"` // White's win% before each ply and at the end
	Moments []moment  `json:"moments"`
	Rescue  *rescue   `json:"rescue,omitempty"`
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func round(f float64) float64 { return math.Round(f*10) / 10 }

func main() {
	in := flag.String("in", "", "input PGN with Slug tags")
	sf := flag.String("stockfish", "", "Stockfish binary")
	pgnOut := flag.String("pgn", "", "write the normalised library here")
	jsonOut := flag.String("json", "", "write the analysis here")
	nodes := flag.Uint64("nodes", 2_000_000, "fusor nodes per candidate")
	sfNodes := flag.Int("sfnodes", 600_000, "Stockfish nodes per check")
	workers := flag.Int("workers", max(1, runtime.GOMAXPROCS(0)-2), "parallel games")
	limit := flag.Int("limit", 0, "only the first n games")
	flag.Parse()

	f, err := os.Open(*in)
	check(err)
	var gs []*fusor.Game
	for r := fusor.NewPGNReader(f); ; {
		g, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			log.Fatalf("%s: %v", g.Tag("Slug"), err)
		}
		gs = append(gs, g)
	}
	if *pgnOut != "" {
		var all []string
		for _, g := range gs {
			all = append(all, g.String())
		}
		check(os.WriteFile(*pgnOut, []byte(strings.Join(all, "\n")), 0o644))
	}
	if *limit > 0 {
		gs = gs[:min(*limit, len(gs))]
	}
	if *jsonOut == "" {
		log.Printf("%d games", len(gs))
		return
	}
	out := make([]record, len(gs))
	var next atomic.Int64
	var wg sync.WaitGroup
	began := time.Now()
	var found, kept atomic.Int64
	for w := 0; w < *workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := start(*sf)
			for {
				i := int(next.Add(1)) - 1
				if i >= len(gs) {
					fmt.Fprintln(s.in, "quit")
					return
				}
				out[i] = analyze(gs[i], s, *nodes, *sfNodes, &found, &kept)
			}
		}()
	}
	wg.Wait()
	data, err := json.Marshal(out)
	check(err)
	check(os.WriteFile(*jsonOut, data, 0o644))
	res, mates := 0, 0
	for _, r := range out {
		if r.Rescue != nil {
			res++
			if r.Rescue.Mate > 0 {
				mates++
			}
		}
	}
	log.Printf("%d games in %.0fs; %d of %d candidate moments confirmed by Stockfish; %d fusion rescues, %d of them proven mates", len(gs), time.Since(began).Seconds(), kept.Load(), found.Load(), res, mates)
}

func analyze(g *fusor.Game, s *stockfish, nodes uint64, sfNodes int, found, kept *atomic.Int64) record {
	r := record{Slug: g.Tag("Slug"), Name: g.Tag("Nickname"), White: g.Tag("White"), Black: g.Tag("Black"), Event: g.Tag("Event"),
		Round: strings.Trim(g.Tag("Round"), "?"), Date: g.Tag("Date"), Result: g.Tag("Result"), Moments: []moment{}}
	boards := []*fusor.Board{g.Board()}
	for _, m := range g.Moves {
		b := boards[len(boards)-1].Copy()
		r.SAN = append(r.SAN, b.SAN(m))
		r.UCI = append(r.UCI, m.UCI())
		b.PushUnchecked(m)
		boards = append(boards, b)
	}
	// Stockfish draws the curve: win[i] is the mover's chance before ply i.
	var win []float64
	for _, b := range boards {
		w := s.eval(b, sfNodes/6).WinPercent()
		win = append(win, w)
		if b.Turn() == fusor.Black {
			w = 100 - w
		}
		r.Win = append(r.Win, round(w))
	}
	loser := map[string]string{"1-0": "black", "0-1": "white"}[r.Result]

	// Candidates are the costliest moves on that curve. Fusor must then find an
	// improvement, and a deeper Stockfish search must confirm both halves.
	idx := []int{}
	loss := func(i int) float64 { return win[i] - (100 - win[i+1]) }
	for i := range g.Moves {
		if loss(i) >= 10 {
			idx = append(idx, i)
		}
	}
	sort.SliceStable(idx, func(a, b int) bool { return loss(idx[a]) > loss(idx[b]) })
	e := fusor.NewEngine(32)
	for _, i := range idx[:min(6, len(idx))] {
		b := boards[i]
		e.Reset()
		l := e.Search(context.Background(), b, fusor.Limits{Nodes: nodes})[0]
		if l.Moves[0] == g.Moves[i] {
			continue
		}
		found.Add(1)
		alt := b.Copy()
		alt.PushUnchecked(l.Moves[0])
		top := s.eval(b, sfNodes).WinPercent()
		played := s.eval(boards[i+1], sfNodes).Neg().WinPercent()
		ours := s.eval(alt, sfNodes).Neg().WinPercent()
		if top-played < 12 || top-ours > 6 || ours-played < 12 {
			continue
		}
		kept.Add(1)
		k := moment{Kind: "swing", Ply: i, Number: b.FullmoveNumber(), Color: b.Turn().String(), FEN: b.FEN(), Played: r.SAN[i],
			Best: b.SAN(l.Moves[0]), Line: b.VariationSAN(l.Moves[:min(7, len(l.Moves))]), WinBest: round(ours), WinAfter: round(played)}
		if n := l.Score.Mate; n > 0 {
			if line, ok := e.ProveMate(b, n); ok {
				k.Mate = (len(line) + 1) / 2
				k.Best, k.Line, k.WinBest = b.SAN(line[0]), b.VariationSAN(line), 100
			}
		}
		if k.WinBest >= 80 && k.WinAfter <= 65 {
			k.Kind = "missed-win"
		}
		r.Moments = append(r.Moments, k)
	}
	turn := -1
	for i, k := range r.Moments {
		if k.Color == loser && k.WinBest >= 35 && (turn < 0 || k.WinBest-k.WinAfter > r.Moments[turn].WinBest-r.Moments[turn].WinAfter) {
			turn = i
		}
	}
	if turn >= 0 {
		r.Moments[turn].Kind = "turning-point"
	}
	sort.Slice(r.Moments, func(a, b int) bool { return r.Moments[a].Ply < r.Moments[b].Ply })

	if loser != "" {
		r.Rescue = findRescue(win, boards, loser)
	}
	return r
}

// findRescue looks for the last position where the loser was clearly worse in
// ordinary chess but, if pieces could merge, had a forced mate. Failing that it
// takes the last one where fusor judges the fusion game to be winning.
func findRescue(win []float64, boards []*fusor.Board, loser string) *rescue {
	e := fusor.NewEngine(8)
	var est *rescue
	seen := 0
	for i := len(boards) - 2; i >= 0 && seen < 30; i-- {
		if boards[i].Turn().String() != loser || win[i] > 35 {
			continue
		}
		seen++
		fb, err := boards[i].WithVariant(fusor.Fusion)
		check(err)
		e.Reset()
		l := e.Search(context.Background(), fb, fusor.Limits{Nodes: 250_000})
		if len(l) == 0 || l[0].Score.WinPercent() < 65 {
			continue
		}
		q := &rescue{Ply: i, Number: fb.FullmoveNumber(), Color: loser, FEN: fb.FEN(), RealWin: round(win[i])}
		line := l[0].Moves
		if n := l[0].Score.Mate; n > 0 && n <= 6 {
			if proof, ok := e.ProveMate(fb, n); ok {
				q.Mate, line = (len(proof)+1)/2, proof
			}
		}
		if q.Mate == 0 {
			if est != nil {
				continue
			}
			// Hold estimates to a much deeper second look.
			e.Reset()
			l = e.Search(context.Background(), fb, fusor.Limits{Nodes: 3_000_000})
			q.Win = round(l[0].Score.WinPercent())
			if q.Win < 70 {
				continue
			}
			line = l[0].Moves[:min(7, len(l[0].Moves))]
		}
		q.Line = fb.VariationSAN(line)
		for _, x := range line {
			q.Moves = append(q.Moves, fb.SAN(x))
			q.UCI = append(q.UCI, x.UCI())
			fb.PushUnchecked(x)
		}
		q.Final = fb.FEN()
		if q.Mate > 0 {
			if !fb.IsCheckmate() {
				log.Fatal("rescue does not end in mate: " + q.FEN)
			}
			return q
		}
		est = q
	}
	return est
}
