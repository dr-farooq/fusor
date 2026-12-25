package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/dr-farooq/fusor"
)

// serveUCI speaks enough of the UCI protocol for chess programs.
func serveUCI(ctx context.Context, in io.Reader, out io.Writer) error {
	b, v := fusor.NewBoard(), fusor.Standard
	e := fusor.NewEngine(64)
	var cancel context.CancelFunc = func() {}
	done := make(chan struct{})
	close(done)
	halt := func() { cancel(); <-done }
	defer halt()

	sc := bufio.NewScanner(in)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 {
			continue
		}
		switch f[0] {
		case "uci":
			fmt.Fprintf(out, "id name fusor %s\nid author the fusor contributors\noption name UCI_Variant type combo default chess var chess var fusion\nuciok\n", version())
		case "isready":
			fmt.Fprintln(out, "readyok")
		case "setoption":
			if len(f) == 5 && strings.EqualFold(f[2], "UCI_Variant") {
				if x, err := fusor.ParseVariant(f[4]); err == nil {
					v = x
				}
			}
		case "ucinewgame":
			halt()
			e.Reset()
		case "position":
			halt()
			fen, moves := fusor.StartingFEN, []string(nil)
			for i, w := range f {
				if w == "moves" {
					moves = f[i+1:]
					f = f[:i]
					break
				}
			}
			if len(f) > 2 && f[1] == "fen" {
				fen = strings.Join(f[2:], " ")
			}
			nb, err := fusor.ParseFENVariant(fen, v)
			for i := 0; err == nil && i < len(moves); i++ {
				_, err = nb.PushUCI(moves[i])
			}
			if err != nil {
				fmt.Fprintln(out, "info string", err)
				continue
			}
			b = nb
		case "go":
			halt()
			l := goLimits(f[1:], b.Turn())
			sctx, stop := context.WithCancel(ctx)
			cancel = stop
			done = make(chan struct{})
			go func(b *fusor.Board, done chan struct{}) {
				defer close(done)
				defer stop()
				lines := e.Search(sctx, b, l)
				if len(lines) == 0 {
					fmt.Fprintln(out, "bestmove 0000")
					return
				}
				x := lines[0]
				score := fmt.Sprintf("cp %d", x.Score.CP)
				if x.Score.Mate != 0 {
					score = fmt.Sprintf("mate %d", x.Score.Mate)
				}
				var pv []string
				for _, m := range x.Moves {
					pv = append(pv, m.UCI())
				}
				fmt.Fprintf(out, "info depth %d score %s nodes %d pv %s\nbestmove %s\n", x.Depth, score, x.Nodes, strings.Join(pv, " "), pv[0])
			}(b.Copy(), done)
		case "stop":
			halt()
		case "d":
			fmt.Fprintf(out, "%s\n%s\n", b, b.FEN())
		case "quit":
			return nil
		}
	}
	<-done
	return sc.Err()
}

func goLimits(f []string, turn fusor.Color) (l fusor.Limits) {
	val := map[string]int{}
	for i := 0; i+1 < len(f); i++ {
		if n, err := strconv.Atoi(f[i+1]); err == nil {
			val[f[i]] = n
		}
	}
	l.Depth, l.Nodes = val["depth"], uint64(max(val["nodes"], 0))
	clock, inc := val["wtime"], val["winc"]
	if turn == fusor.Black {
		clock, inc = val["btime"], val["binc"]
	}
	ms := val["movetime"]
	if ms == 0 && clock > 0 {
		left := 30
		if n := val["movestogo"]; n > 0 {
			left = n + 1
		}
		ms = max(min(clock/left+inc*3/4, clock/2)-10, 1)
	}
	l.Time = time.Duration(ms) * time.Millisecond
	if l == (fusor.Limits{}) {
		l.Depth = 64 // "go infinite": run until stop
	}
	return
}
