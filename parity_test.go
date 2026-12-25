package fusor

import (
	"bufio"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The fixture records random games played by the engine behind fusorchess.com:
// position, every legal move, the move chosen, and the result. Set
// FUSOR_PARITY to a glob of extra .tsv files for a longer run.

func liveState(t *testing.T, s string) *Board {
	f := strings.Split(s, "|")
	var rows []string
	sq := strings.Split(f[5], "/")
	for r := 0; r < 8; r++ {
		row := ""
		for _, x := range sq[r*8 : r*8+8] {
			if x == "-" {
				row += "1"
				continue
			}
			y := x[1:]
			if x[0] == 'b' {
				y = strings.ToLower(y)
			}
			if len(y) > 1 {
				y = "(" + y + ")"
			}
			row += y
		}
		rows = append(rows, row)
	}
	ep := "-"
	if f[4] != "-" {
		n, _ := strconv.Atoi(f[4])
		ep = Square(n ^ 56).String()
	}
	b, err := ParseFENVariant(strings.Join(rows, "/")+" "+f[0]+" "+f[3]+" "+ep+" "+f[1]+" "+f[2], Fusion)
	if err != nil {
		t.Fatalf("%v: %s", err, s)
	}
	return b
}

func liveMove(m Move) string {
	s := strconv.Itoa(int(m.From())^56) + "-" + strconv.Itoa(int(m.To())^56) + "(" + m.Moving().String() + ")"
	if m.Promotion() != NoPart {
		s += "=" + m.Promotion().String()
	}
	if m.IsEnPassant() {
		s += "e"
	}
	return s
}

func checkParity(t *testing.T, r io.Reader) (n int) {
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 1<<20)
	var expect *Board
	for sc.Scan() {
		n++
		f := strings.Split(sc.Text(), "\t")
		b := liveState(t, f[0])
		// Recorded games stop at 200 plies; the next row then starts a new game.
		if expect != nil && b.FEN() != StartingFEN && expect.pos != b.pos {
			t.Fatalf("after move:\n got %s\nwant %s", expect.FEN(), b.FEN())
		}
		var got []string
		byLive := map[string]Move{}
		for _, m := range b.LegalMoves() {
			got = append(got, liveMove(m))
			byLive[liveMove(m)] = m
		}
		sort.Strings(got)
		if g := strings.Join(got, " "); g != f[1] {
			t.Fatalf("legal moves differ in %s\n got %s\nwant %s", b.FEN(), g, f[1])
		}
		o, over := b.Outcome()
		want := map[string]Termination{"checkmate": Checkmate, "stalemate": Stalemate, "insufficient": InsufficientMaterial, "fifty-move": FiftyMoves}[f[3]]
		if over != (f[3] != "-") || o.Termination != want {
			t.Fatalf("outcome %q, want %q in %s", o.Termination, f[3], b.FEN())
		}
		expect = nil
		if f[2] != "-" {
			b.push(byLive[f[2]])
			expect = b
		}
	}
	return n
}

func TestLiveParity(t *testing.T) {
	t.Parallel()
	f, err := os.Open("testdata/live-parity.tsv.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d positions agree", checkParity(t, z))
	extra, _ := filepath.Glob(os.Getenv("FUSOR_PARITY"))
	for _, name := range extra {
		t.Run(filepath.Base(name), func(t *testing.T) {
			t.Parallel()
			f, err := os.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			t.Logf("%d positions agree", checkParity(t, f))
		})
	}
}
