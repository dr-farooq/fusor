package fusor

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Game is a PGN game: its tags and mainline.
type Game struct {
	Tags  map[string]string
	order []string
	start position
	Moves []Move
}

// NewGame wraps the moves played on b so they can be written as PGN.
func NewGame(b *Board) *Game {
	g := &Game{Tags: map[string]string{}, start: b.pos, Moves: b.MoveStack()}
	if len(b.stack) > 0 {
		g.start = b.stack[0].pos
	}
	g.SetTag("Result", b.Result())
	if b.Variant() == Fusion {
		g.SetTag("Variant", "Fusion")
	}
	if fen := (&Board{pos: g.start}).FEN(); fen != StartingFEN {
		g.SetTag("SetUp", "1")
		g.SetTag("FEN", fen)
	}
	return g
}

// Tag returns a header value, or "".
func (g *Game) Tag(name string) string { return g.Tags[name] }

// SetTag sets a header, keeping insertion order for output.
func (g *Game) SetTag(name, value string) {
	if g.Tags == nil {
		g.Tags = map[string]string{}
	}
	if _, ok := g.Tags[name]; !ok {
		g.order = append(g.order, name)
	}
	g.Tags[name] = value
}

// Board returns the starting position.
func (g *Game) Board() *Board { return &Board{pos: g.start} }

// End returns the final position with full history.
func (g *Game) End() *Board {
	b := g.Board()
	for _, m := range g.Moves {
		b.push(m)
	}
	return b
}

// String formats the game as PGN.
func (g *Game) String() string {
	var sb strings.Builder
	esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	for _, k := range g.order {
		fmt.Fprintf(&sb, "[%s \"%s\"]\n", k, esc.Replace(g.Tags[k]))
	}
	sb.WriteByte('\n')
	res := g.Tags["Result"]
	if res == "" {
		res = "*"
	}
	col := 0
	for _, w := range append(strings.Fields(g.Board().VariationSAN(g.Moves)), res) {
		if col > 0 && col+1+len(w) > 80 {
			sb.WriteByte('\n')
			col = 0
		} else if col > 0 {
			sb.WriteByte(' ')
			col++
		}
		sb.WriteString(w)
		col += len(w)
	}
	sb.WriteByte('\n')
	return sb.String()
}

// PGNReader streams games from a PGN file of any size.
type PGNReader struct {
	r    *bufio.Reader
	line string
	eof  bool
	err  error
}

// NewPGNReader reads games from r.
func NewPGNReader(r io.Reader) *PGNReader {
	p := &PGNReader{r: bufio.NewReaderSize(r, 1<<16)}
	p.advance()
	p.line = strings.TrimPrefix(p.line, "\ufeff")
	return p
}

func (p *PGNReader) advance() {
	s, err := p.r.ReadString('\n')
	p.line = s
	if err != nil {
		p.eof = s == ""
		if !errors.Is(err, io.EOF) {
			p.err = err
			p.eof = true
		}
	}
}

// Next returns the next game, or io.EOF. When a game has an unreadable move, Next
// returns the game up to that point together with an error; reading can continue.
func (p *PGNReader) Next() (*Game, error) {
	for !p.eof && strings.TrimSpace(p.line) == "" {
		p.advance()
	}
	if p.eof {
		if p.err != nil {
			return nil, p.err
		}
		return nil, io.EOF
	}
	g := &Game{Tags: map[string]string{}}
	for !p.eof {
		s := strings.TrimSpace(p.line)
		if s != "" && s[0] == '%' {
			p.advance()
			continue
		}
		if s == "" || s[0] != '[' {
			break
		}
		if name, val, ok := parseTag(s); ok {
			g.SetTag(name, val)
		}
		p.advance()
	}
	var text strings.Builder
	inComment := false
	for !p.eof {
		if s := strings.TrimSpace(p.line); !inComment && strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
			break // next game's header
		}
		inComment = commentOpen(p.line, inComment)
		if inComment || p.line[0] != '%' {
			text.WriteString(p.line)
		}
		p.advance()
	}

	fen, v := g.Tags["FEN"], Standard
	if x := strings.ToLower(g.Tags["Variant"]); x == "fusion" || x == "fusor" {
		v = Fusion
	}
	if fen == "" {
		fen = StartingFEN
	}
	b, err := ParseFENVariant(fen, v)
	if err != nil {
		return g, err
	}
	g.start = b.pos
	err = readMoves(text.String(), b, g)
	g.Moves = b.MoveStack()
	return g, err
}

func commentOpen(line string, open bool) bool {
	for _, c := range line {
		switch {
		case open:
			open = c != '}'
		case c == '{':
			open = true
		case c == ';':
			return false
		}
	}
	return open
}

func parseTag(s string) (name, val string, ok bool) {
	s = strings.TrimSpace(strings.Trim(s, "[]"))
	i := strings.IndexByte(s, '"')
	j := strings.LastIndexByte(s, '"')
	if i < 1 || j <= i {
		return
	}
	val = strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(s[i+1 : j])
	return strings.TrimSpace(s[:i]), val, true
}

func readMoves(t string, b *Board, g *Game) error {
	depth := 0
	for i := 0; i < len(t); {
		switch c := t[i]; {
		case c == '{':
			j := strings.IndexByte(t[i:], '}')
			if j < 0 {
				return nil
			}
			i += j + 1
		case c == ';':
			j := strings.IndexByte(t[i:], '\n')
			if j < 0 {
				return nil
			}
			i += j + 1
		case c == '(':
			depth++
			i++
		case c == ')':
			depth = max(depth-1, 0)
			i++
		case c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '.':
			i++
		default:
			j := i
			for j < len(t) && !strings.ContainsRune(" \n\r\t{}();", rune(t[j])) {
				j++
			}
			if j == i {
				i++
				continue
			}
			w := t[i:j]
			i = j
			if depth > 0 || w[0] == '$' {
				continue
			}
			switch w {
			case "1-0", "0-1", "1/2-1/2", "*":
				if g.Tags["Result"] == "" {
					g.SetTag("Result", w)
				}
				return nil
			}
			// Strip a move number: "12.", "12...", "12.e4".
			if k := strings.TrimLeft(w, "0123456789"); k == "" {
				continue
			} else if k[0] == '.' {
				if w = strings.TrimLeft(k, "."); w == "" {
					continue
				}
			}
			if strings.Trim(w, "!?") == "" {
				continue
			}
			if _, err := b.PushSAN(w); err != nil {
				return fmt.Errorf("move %d: %w", len(b.stack)/2+1, err)
			}
		}
	}
	return nil
}

// ReadGame parses a single PGN game from a string.
func ReadGame(pgn string) (*Game, error) {
	return NewPGNReader(strings.NewReader(pgn)).Next()
}
