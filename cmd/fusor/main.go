// Command fusor plays, checks, explains and simulates chess and fusion chess.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/dr-farooq/fusor"
	"github.com/dr-farooq/fusor/internal/ops"
)

const usage = `fusor - chess and fusion chess for programs and people

usage: fusor <command> [flags]

  explain    everything about a position: status, material, threats, best lines
  legal      list legal moves
  move       play moves and print the new position
  best       search for the best move
  analyze    grade every move of a PGN game, or of a famous one
  simulate   play many games in parallel and report the statistics
  games      search the built-in library of famous games
  perft      count positions, the standard move generator test
  bench      measure speed on this machine
  mcp        run as an MCP server on stdin/stdout
  uci        run as a UCI engine for chess programs
  version    print the version

Every command takes --json. Positions are given with --fen, --moves, or both.
Use --variant fusion for chess where pieces merge.

examples:
  fusor explain --moves "e4 e5 Qh5 Nc6 Bc4 Nf6"
  fusor legal --fen "4k3/8/8/8/8/8/8/(RB)3K3 w - - 0 1" --json
  fusor simulate --variant fusion --games 1000 --seed 42
  fusor analyze --game "immortal anderssen"
  fusor analyze game.pgn

Docs: https://www.fusorchess.com/engine`

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdin, os.Stdout); err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "fusor:", err)
		}
		os.Exit(1)
	}
}

func version() string {
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		return bi.Main.Version
	}
	return "(devel)"
}

type texter interface{ Text() string }

func run(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		fmt.Fprintln(out, usage)
		return nil
	}
	cmd := args[0]
	fs := flag.NewFlagSet("fusor "+cmd, flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	var p ops.Position
	var s ops.Search
	position := func() {
		fs.StringVar(&p.FEN, "fen", "", "position (default: starting position)")
		fs.StringVar(&p.Moves, "moves", "", "moves to play first, SAN or UCI")
		fs.StringVar(&p.Variant, "variant", "", "standard or fusion")
	}
	limits := func() {
		fs.IntVar(&s.Depth, "depth", 0, "search depth")
		fs.Uint64Var(&s.Nodes, "nodes", 0, "search nodes (default 1000000)")
		fs.IntVar(&s.Millis, "movetime", 0, "search time in milliseconds")
		fs.IntVar(&s.Lines, "lines", 0, "number of lines")
	}
	// parse accepts flags before and after positional arguments.
	parse := func() ([]string, error) {
		var pos []string
		rest := args[1:]
		for {
			if err := fs.Parse(rest); err != nil {
				return nil, err
			}
			if fs.NArg() == 0 {
				return pos, nil
			}
			pos = append(pos, fs.Arg(0))
			rest = fs.Args()[1:]
		}
	}
	print := func(v any, text string) error {
		if *asJSON {
			e := json.NewEncoder(out)
			e.SetEscapeHTML(false)
			return e.Encode(v)
		}
		_, err := fmt.Fprintln(out, text)
		return err
	}
	reply := func(v texter, err error) error {
		if err != nil {
			return err
		}
		return print(v, v.Text())
	}
	none := func(a []string) error {
		if len(a) > 0 {
			return fmt.Errorf("unexpected argument %q (positions go in --fen or --moves)", a[0])
		}
		return nil
	}

	switch cmd {
	case "help", "-h", "--help":
		fmt.Fprintln(out, usage)
		return nil

	case "version", "--version":
		if _, err := parse(); err != nil {
			return err
		}
		return print(map[string]string{"version": version(), "go": runtime.Version()}, "fusor "+version())

	case "legal":
		position()
		from := fs.String("from", "", "only moves from this square")
		a, err := parse()
		if err = errors.Join(err, none(a)); err != nil {
			return err
		}
		r, err := ops.Legal(p, *from)
		return reply(r, err)

	case "move", "play", "show":
		position()
		a, err := parse()
		if err != nil {
			return err
		}
		p.Moves += " " + strings.Join(a, " ")
		r, err := ops.Play(p)
		return reply(r, err)

	case "best", "bestmove":
		position()
		limits()
		a, err := parse()
		if err = errors.Join(err, none(a)); err != nil {
			return err
		}
		r, err := ops.Best(ctx, p, s)
		return reply(r, err)

	case "explain":
		position()
		limits()
		a, err := parse()
		if err = errors.Join(err, none(a)); err != nil {
			return err
		}
		r, err := ops.Explain(ctx, p, s)
		return reply(r, err)

	case "analyze", "analyse":
		game := fs.String("game", "", "a library game: slug or search words")
		nodes := fs.Uint64("nodes", 0, "nodes per position (default 200000)")
		a, err := parse()
		if err != nil {
			return err
		}
		pgn := ""
		if *game == "" {
			var data []byte
			switch {
			case len(a) == 1 && a[0] != "-":
				data, err = os.ReadFile(a[0])
			case len(a) == 1:
				data, err = io.ReadAll(in)
			default:
				return errors.New("give one PGN file, - for stdin, or --game")
			}
			if err != nil {
				return err
			}
			pgn = string(data)
		}
		r, err := ops.Analyze(ctx, pgn, *game, *nodes)
		return reply(r, err)

	case "simulate", "sim":
		o := fusor.SimOptions{}
		variant := fs.String("variant", "", "standard or fusion")
		fs.IntVar(&o.Games, "games", 100, "number of games")
		fs.Uint64Var(&o.Seed, "seed", 1, "random seed; same seed, same result")
		nodes := fs.Uint64("nodes", 1000, "search nodes per move for both sides; 0 plays random moves")
		white := fs.Int64("white-nodes", -1, "override --nodes for white")
		black := fs.Int64("black-nodes", -1, "override --nodes for black")
		fs.IntVar(&o.OpeningPlies, "opening-plies", 6, "random moves at the start of each game")
		fs.IntVar(&o.MaxPlies, "max-plies", 400, "call the game a draw after this many plies")
		fs.IntVar(&o.Workers, "workers", 0, "parallel games (default: all CPUs)")
		fs.StringVar(&o.FEN, "fen", "", "starting position")
		file := fs.String("pgn", "", "write the games to this file")
		a, err := parse()
		if err = errors.Join(err, none(a)); err != nil {
			return err
		}
		if o.Variant, err = fusor.ParseVariant(*variant); err != nil {
			return err
		}
		if *variant == "" && strings.Contains(o.FEN, "(") {
			o.Variant = fusor.Fusion
		}
		if o.OpeningPlies <= 0 {
			o.OpeningPlies = -1
		}
		o.White.Nodes, o.Black.Nodes = *nodes, *nodes
		if *white >= 0 {
			o.White.Nodes = uint64(*white)
		}
		if *black >= 0 {
			o.Black.Nodes = uint64(*black)
		}
		o.Random = o.White.Nodes == 0 && o.Black.Nodes == 0
		if *file != "" {
			all := make([]string, o.Games)
			o.OnGame = func(i int, g *fusor.Game) { all[i] = g.String() }
			defer func() {
				if err := os.WriteFile(*file, []byte(strings.Join(all, "\n")), 0o644); err != nil {
					fmt.Fprintln(os.Stderr, "fusor:", err)
				}
			}()
		}
		r, err := fusor.Simulate(ctx, o)
		if err != nil {
			return err
		}
		return print(r, ops.SimText(r))

	case "games":
		a, err := parse()
		if err != nil {
			return err
		}
		r, err := ops.Games(strings.Join(a, " "))
		return reply(r, err)

	case "perft":
		position()
		depth := fs.Int("depth", 5, "depth")
		a, err := parse()
		if err = errors.Join(err, none(a)); err != nil {
			return err
		}
		b, err := p.Board()
		if err != nil {
			return err
		}
		t := time.Now()
		n := b.Perft(*depth)
		d := time.Since(t).Seconds()
		return print(map[string]any{"depth": *depth, "nodes": n, "seconds": d, "nodes_per_second": perSecond(float64(n), d)},
			fmt.Sprintf("perft(%d) = %d  %.3fs  %.0fM positions/s", *depth, n, d, perSecond(float64(n), d)/1e6))

	case "bench":
		if _, err := parse(); err != nil {
			return err
		}
		r := bench(ctx)
		return print(r, r.Text())

	case "mcp":
		return serveMCP(ctx, in, out)

	case "uci":
		return serveUCI(ctx, in, out)
	}
	return fmt.Errorf("unknown command %q; run fusor help", cmd)
}

// perSecond is 0 when the clock was too coarse to measure the run, which happens
// on Windows. Dividing would give infinity, which JSON cannot hold.
func perSecond(n, seconds float64) float64 {
	if seconds <= 0 {
		return 0
	}
	return n / seconds
}

type benchReply struct {
	CPUs     int     `json:"cpus"`
	Go       string  `json:"go"`
	Arch     string  `json:"arch"`
	Perft    float64 `json:"standard_positions_per_second"`
	PerftFus float64 `json:"fusion_positions_per_second"`
	Search   float64 `json:"search_nodes_per_second"`
	Random   float64 `json:"random_games_per_second"`
}

func (r *benchReply) Text() string {
	return fmt.Sprintf("%s %s, %d CPUs\nstandard move generation  %.0fM positions/s (one thread)\nfusion move generation    %.0fM positions/s (one thread)\nsearch                    %.1fM nodes/s (one thread)\nrandom games              %.0f games/s (all CPUs)",
		r.Go, r.Arch, r.CPUs, r.Perft/1e6, r.PerftFus/1e6, r.Search/1e6, r.Random)
}

func bench(ctx context.Context) *benchReply {
	r := &benchReply{CPUs: runtime.GOMAXPROCS(0), Go: runtime.Version(), Arch: runtime.GOOS + "/" + runtime.GOARCH}
	rate := func(b *fusor.Board, depth int) float64 {
		best := 0.0
		for i := 0; i < 5; i++ {
			t := time.Now()
			n := b.Perft(depth)
			best = max(best, perSecond(float64(n), time.Since(t).Seconds()))
		}
		return best
	}
	r.Perft = rate(fusor.NewBoard(), 5)
	r.PerftFus = rate(fusor.NewFusionBoard(), 4)
	b, _ := fusor.ParseFEN("r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1")
	t := time.Now()
	nodes := fusor.NewEngine(16).Search(ctx, b, fusor.Limits{Nodes: 3_000_000})[0].Nodes
	r.Search = perSecond(float64(nodes), time.Since(t).Seconds())
	if s, err := fusor.Simulate(ctx, fusor.SimOptions{Games: 5000, Random: true, MaxPlies: 1000}); err == nil {
		r.Random = perSecond(float64(s.Games), s.Seconds)
	}
	return r
}
