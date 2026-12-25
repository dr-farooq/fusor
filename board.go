package fusor

import (
	"errors"
	"fmt"
	"math/bits"
	"strconv"
	"strings"
)

// Variant selects the rules.
type Variant uint8

const (
	// Standard is ordinary FIDE chess.
	Standard Variant = iota
	// Fusion is Fusor chess: friendly pieces can merge, move as either, and split.
	Fusion
)

func (v Variant) String() string {
	if v == Fusion {
		return "fusion"
	}
	return "standard"
}

// ParseVariant reads "standard" (or "chess") and "fusion" (or "fusor").
func ParseVariant(s string) (Variant, error) {
	switch strings.ToLower(s) {
	case "", "standard", "chess":
		return Standard, nil
	case "fusion", "fusor":
		return Fusion, nil
	}
	return Standard, fmt.Errorf("unknown variant %q (use standard or fusion)", s)
}

// StartingFEN is the initial position of both variants.
const StartingFEN = "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1"

// Errors returned by move and position parsing; test with errors.Is.
var (
	ErrIllegalMove   = errors.New("illegal move")
	ErrAmbiguousMove = errors.New("ambiguous move")
	ErrInvalidMove   = errors.New("invalid move")
	ErrInvalidFEN    = errors.New("invalid FEN")
)

type undo struct {
	pos  position
	move Move
}

// Board is a game in progress: a position plus the moves that led to it.
// The method set follows python-chess, in Go naming.
//
// A Board is not safe for concurrent mutation; use Copy to hand one to another
// goroutine.
type Board struct {
	pos   position
	stack []undo
}

// NewBoard returns the standard chess starting position.
func NewBoard() *Board { return NewVariantBoard(Standard) }

// NewFusionBoard returns the Fusor chess starting position.
func NewFusionBoard() *Board { return NewVariantBoard(Fusion) }

// NewVariantBoard returns the starting position of v.
func NewVariantBoard(v Variant) *Board {
	b, err := ParseFENVariant(StartingFEN, v)
	if err != nil {
		panic(err)
	}
	return b
}

// ParseFEN reads a FEN string. A position containing a fused piece, written
// "(RB)", is read as Fusion; anything else as Standard.
func ParseFEN(fen string) (*Board, error) {
	v := Standard
	if strings.Contains(fen, "(") {
		v = Fusion
	}
	return ParseFENVariant(fen, v)
}

// ParseFENVariant reads a FEN string under the given rules. The clock fields
// may be omitted.
func ParseFENVariant(fen string, v Variant) (*Board, error) {
	bad := func(f string, a ...any) (*Board, error) {
		return nil, fmt.Errorf("%w: %s", ErrInvalidFEN, fmt.Sprintf(f, a...))
	}
	f := strings.Fields(fen)
	if len(f) < 1 || len(f) > 6 {
		return bad("want 1 to 6 fields, got %d", len(f))
	}
	b := &Board{}
	p := &b.pos
	p.ep, p.full, p.fusion = -1, 1, v == Fusion
	rows := strings.Split(f[0], "/")
	if len(rows) != 8 {
		return bad("want 8 ranks, got %d", len(rows))
	}
	for i, row := range rows {
		file := 0
		for j := 0; j < len(row); j++ {
			c := row[j]
			if c >= '1' && c <= '8' {
				file += int(c - '0')
				continue
			}
			tok := row[j : j+1]
			if c == '(' {
				end := strings.IndexByte(row[j:], ')')
				if end < 0 {
					return bad("unclosed ( in rank %d", 8-i)
				}
				tok = row[j+1 : j+end]
				j += end
				if v != Fusion {
					return bad("fused piece (%s) needs the fusion variant", tok)
				}
				if len(tok) < 2 || len(tok) > MaxFusion {
					return bad("fused piece (%s) must have 2 or 3 parts", tok)
				}
			}
			col := White
			if tok[0] >= 'a' {
				col = Black
			}
			var ps []Part
			for k := 0; k < len(tok); k++ {
				x := partFromLetter(tok[k])
				if x == NoPart || (tok[k] >= 'a') != (col == Black) {
					return bad("bad piece %q", tok)
				}
				if x == King && len(tok) > 1 {
					return bad("the king cannot be fused")
				}
				ps = append(ps, x)
			}
			if file > 7 {
				return bad("rank %d is too long", 8-i)
			}
			p.put((7-i)*8+file, NewPiece(col, ps...))
			file++
		}
		if file != 8 {
			return bad("rank %d has %d squares", 8-i, file)
		}
	}
	for c := White; c <= Black; c++ {
		if n := bits.OnesCount64(p.part[King] & p.col[c]); n != 1 {
			return bad("%s has %d kings", c, n)
		}
	}
	if v == Standard && p.part[Pawn]&(rank1|rank8) != 0 {
		return bad("pawn on the first or last rank")
	}
	if len(f) > 1 {
		switch f[1] {
		case "w":
		case "b":
			p.turn = Black
		default:
			return bad("side to move must be w or b, got %q", f[1])
		}
	}
	if p.attacked(int(p.king[p.turn^1]), p.occ(), p.turn) {
		return bad("the side not to move is in check")
	}
	if len(f) > 2 && f[2] != "-" {
		for _, c := range f[2] {
			i := strings.IndexRune("KQkq", c)
			if i < 0 {
				return bad("bad castling field %q", f[2])
			}
			home, col := i/2*56, Color(i/2)
			rook := home + 7 - i%2*7
			// Silently drop rights the pieces cannot support, as other tools do.
			if int(p.king[col]) == home+4 && p.part[Rook]&p.col[col]>>rook&1 != 0 {
				p.castle |= 1 << i
			}
		}
	}
	if len(f) > 3 && f[3] != "-" {
		s, ok := ParseSquare(f[3])
		if !ok {
			return bad("bad en passant square %q", f[3])
		}
		ep := int(s)
		if p.fusion {
			// Ranks 2..7 only: a skipped square is never on the edge, and the
			// capturer must have a rank to come from.
			if p.occ()>>ep&1 != 0 || s.Rank() == 0 || s.Rank() == 7 {
				return bad("bad en passant square %q", f[3])
			}
			p.ep = int8(ep)
		} else {
			d := 8
			if p.turn == White {
				d = -8
			}
			if s.Rank() != 5-3*int(p.turn) || p.part[Pawn]&p.col[p.turn^1]>>(ep+d)&1 == 0 || p.occ()>>ep&1 != 0 {
				return bad("bad en passant square %q", f[3])
			}
			if p.epPossible(ep) {
				p.ep = int8(ep)
			}
		}
	}
	for i, dst := range []*uint16{&p.half, &p.full} {
		if len(f) > 4+i {
			n, err := strconv.ParseUint(f[4+i], 10, 16)
			if err != nil {
				return bad("bad clock %q", f[4+i])
			}
			*dst = uint16(n)
		}
	}
	p.full = max(p.full, 1)
	p.hash ^= zobCastle[p.castle]
	if p.ep >= 0 {
		p.hash ^= zobEP[p.ep]
	}
	if p.turn == Black {
		p.hash ^= zobTurn
	}
	return b, nil
}

// FEN returns the position in Forsyth-Edwards Notation. Fused pieces appear in
// parentheses: "(RB)". For standard chess the en passant square is present only
// when a capture is legal.
func (b *Board) FEN() string {
	p := &b.pos
	var sb strings.Builder
	sb.WriteString(b.BoardFEN())
	sb.WriteString([2]string{" w ", " b "}[p.turn])
	for i := 0; i < 4; i++ {
		if p.castle>>i&1 != 0 {
			sb.WriteByte("KQkq"[i])
		}
	}
	if p.castle == 0 {
		sb.WriteByte('-')
	}
	fmt.Fprintf(&sb, " %s %d %d", Square(p.ep), p.half, p.full)
	return sb.String()
}

// BoardFEN returns only the piece placement field.
func (b *Board) BoardFEN() string {
	var sb strings.Builder
	for r := 7; r >= 0; r-- {
		gap := 0
		for f := 0; f < 8; f++ {
			pc := b.pos.sq[r*8+f]
			if pc == 0 {
				gap++
				continue
			}
			if gap > 0 {
				sb.WriteByte('0' + byte(gap))
				gap = 0
			}
			sb.WriteString(pc.Symbol())
		}
		if gap > 0 {
			sb.WriteByte('0' + byte(gap))
		}
		if r > 0 {
			sb.WriteByte('/')
		}
	}
	return sb.String()
}

// String draws the board, white at the bottom.
func (b *Board) String() string {
	w := 1
	for _, pc := range b.pos.sq {
		w = max(w, len(pc.Symbol()))
	}
	var sb strings.Builder
	for r := 7; r >= 0; r-- {
		var row strings.Builder
		for f := 0; f < 8; f++ {
			fmt.Fprintf(&row, "%-*s ", w, b.pos.sq[r*8+f].Symbol())
		}
		sb.WriteString(strings.TrimRight(row.String(), " "))
		if r > 0 {
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

// Variant reports which rules the board uses.
func (b *Board) Variant() Variant {
	if b.pos.fusion {
		return Fusion
	}
	return Standard
}

// WithVariant returns the same position, without history, under other rules.
func (b *Board) WithVariant(v Variant) (*Board, error) { return ParseFENVariant(b.FEN(), v) }

func (b *Board) Turn() Color         { return b.pos.turn }
func (b *Board) FullmoveNumber() int { return int(b.pos.full) }
func (b *Board) HalfmoveClock() int  { return int(b.pos.half) }

// Ply is the number of half-moves played since the start of a normal game.
func (b *Board) Ply() int { return 2*(int(b.pos.full)-1) + int(b.pos.turn) }

// Hash is a 64-bit Zobrist key. Equal positions have equal keys.
func (b *Board) Hash() uint64 { return b.pos.hash }

// PieceAt returns the piece on s, or 0 when empty.
func (b *Board) PieceAt(s Square) Piece {
	if s < 0 || s > 63 {
		return 0
	}
	return b.pos.sq[s]
}

// King returns the square of c's king.
func (b *Board) King(c Color) Square { return Square(b.pos.king[c&1]) }

// EnPassant returns the en passant target square, or NoSquare.
func (b *Board) EnPassant() Square { return Square(b.pos.ep) }

// Attackers lists the squares from which c attacks s.
func (b *Board) Attackers(c Color, s Square) []Square {
	var out []Square
	for t := b.pos.attackersTo(int(s&63), b.pos.occ(), c); t != 0; t &= t - 1 {
		out = append(out, Square(bits.TrailingZeros64(t)))
	}
	return out
}

// IsAttackedBy reports whether c attacks s.
func (b *Board) IsAttackedBy(c Color, s Square) bool {
	return b.pos.attacked(int(s&63), b.pos.occ(), c)
}

// LegalMoves returns every legal move. The slice is the caller's.
func (b *Board) LegalMoves() []Move { return b.pos.gen(make([]Move, 0, 64), false) }

// AppendLegalMoves appends legal moves to dst, avoiding allocation in hot loops.
func (b *Board) AppendLegalMoves(dst []Move) []Move { return b.pos.gen(dst, false) }

// IsLegal reports whether m can be played now.
func (b *Board) IsLegal(m Move) bool {
	for _, x := range b.LegalMoves() {
		if x == m {
			return true
		}
	}
	return false
}

func (b *Board) hasLegalMove() bool {
	var buf [256]Move
	return len(b.pos.gen(buf[:0], false)) > 0
}

// Push plays a legal move.
func (b *Board) Push(m Move) error {
	if !b.IsLegal(m) {
		return fmt.Errorf("%w: %s in %s", ErrIllegalMove, m, b.FEN())
	}
	b.push(m)
	return nil
}

// PushUnchecked plays m without a legality check. Only pass moves that came
// from LegalMoves on this exact position.
func (b *Board) PushUnchecked(m Move) { b.push(m) }

func (b *Board) push(m Move) {
	b.stack = append(b.stack, undo{b.pos, m})
	b.pos.make(m)
}

// Pop undoes and returns the last move, or NoMove if there is none.
func (b *Board) Pop() Move {
	n := len(b.stack)
	if n == 0 {
		return NoMove
	}
	u := b.stack[n-1]
	b.stack = b.stack[:n-1]
	b.pos = u.pos
	return u.move
}

// Peek returns the last move played, or NoMove.
func (b *Board) Peek() Move {
	if len(b.stack) == 0 {
		return NoMove
	}
	return b.stack[len(b.stack)-1].move
}

// MoveStack returns the moves played so far.
func (b *Board) MoveStack() []Move {
	out := make([]Move, len(b.stack))
	for i, u := range b.stack {
		out[i] = u.move
	}
	return out
}

// Copy returns an independent copy including history.
func (b *Board) Copy() *Board {
	return &Board{b.pos, append([]undo(nil), b.stack...)}
}

// ParseUCI reads "e2e4", "e7e8q" or a fusion move such as "a1d4/r", and checks
// that it is legal.
func (b *Board) ParseUCI(s string) (Move, error) {
	for _, m := range b.LegalMoves() {
		if m.String() == s {
			return m, nil
		}
	}
	if len(s) < 4 {
		return NoMove, fmt.Errorf("%w: %q", ErrInvalidMove, s)
	}
	_, ok1 := ParseSquare(s[:2])
	_, ok2 := ParseSquare(s[2:4])
	if !ok1 || !ok2 {
		return NoMove, fmt.Errorf("%w: %q", ErrInvalidMove, s)
	}
	return NoMove, fmt.Errorf("%w: %s in %s", ErrIllegalMove, s, b.FEN())
}

// PushUCI parses and plays a UCI move.
func (b *Board) PushUCI(s string) (Move, error) {
	m, err := b.ParseUCI(s)
	if err == nil {
		b.push(m)
	}
	return m, err
}

// ParseMove accepts either UCI or SAN.
func (b *Board) ParseMove(s string) (Move, error) {
	if m, err := b.ParseUCI(s); err == nil {
		return m, nil
	}
	return b.ParseSAN(s)
}

// PushMove parses a UCI or SAN move and plays it.
func (b *Board) PushMove(s string) (Move, error) {
	m, err := b.ParseMove(s)
	if err == nil {
		b.push(m)
	}
	return m, err
}

// IsCapture reports whether m takes an enemy piece.
func (b *Board) IsCapture(m Move) bool {
	t := b.pos.sq[m.To()]
	return m.IsEnPassant() || t != 0 && t.Color() != b.pos.turn
}

// IsFuse reports whether m lands on a friendly piece and merges with it.
func (b *Board) IsFuse(m Move) bool {
	t := b.pos.sq[m.To()]
	return !m.IsCastling() && t != 0 && t.Color() == b.pos.turn
}

// GivesCheck reports whether m checks the opponent.
func (b *Board) GivesCheck(m Move) bool {
	q := b.pos
	q.make(m)
	return q.inCheck()
}

func (b *Board) IsCheck() bool     { return b.pos.inCheck() }
func (b *Board) IsCheckmate() bool { return b.pos.inCheck() && !b.hasLegalMove() }
func (b *Board) IsStalemate() bool { return !b.pos.inCheck() && !b.hasLegalMove() }

// IsInsufficientMaterial reports whether neither side can possibly mate.
// Fusion chess only counts bare kings, as on fusorchess.com.
func (b *Board) IsInsufficientMaterial() bool {
	p := &b.pos
	occ := p.occ()
	if occ == p.part[King] {
		return true
	}
	if p.fusion || p.part[Pawn]|p.part[Rook]|p.part[Queen] != 0 {
		return false
	}
	minors := occ &^ p.part[King]
	if bits.OnesCount64(minors) == 1 {
		return true
	}
	const dark uint64 = 0xAA55AA55AA55AA55
	return p.part[Knight] == 0 && (minors&dark == 0 || minors&^dark == 0)
}

// IsRepetition reports whether the current position has occurred n times.
func (b *Board) IsRepetition(n int) bool {
	seen := 1
	for i := len(b.stack) - 2; i >= 0 && seen < n; i -= 2 {
		if b.stack[i].pos.hash == b.pos.hash {
			seen++
		}
		if b.stack[i].pos.half == 0 {
			break
		}
	}
	return seen >= n
}

// CanClaimDraw reports a claimable threefold repetition or fifty-move draw.
func (b *Board) CanClaimDraw() bool { return b.pos.half >= 100 || b.IsRepetition(3) }

// Termination says how a game ended.
type Termination string

const (
	Checkmate            Termination = "checkmate"
	Stalemate            Termination = "stalemate"
	InsufficientMaterial Termination = "insufficient material"
	SeventyFiveMoves     Termination = "seventy-five-move rule"
	FivefoldRepetition   Termination = "fivefold repetition"
	FiftyMoves           Termination = "fifty-move rule"
	ThreefoldRepetition  Termination = "threefold repetition"
)

// Outcome is a finished game's result.
type Outcome struct {
	Termination Termination
	Winner      Color // meaningful only when Draw is false
	Draw        bool
}

// Result is "1-0", "0-1" or "1/2-1/2".
func (o Outcome) Result() string {
	switch {
	case o.Draw:
		return "1/2-1/2"
	case o.Winner == White:
		return "1-0"
	}
	return "0-1"
}

// Outcome returns the result and true once the game is over. Standard chess
// ends automatically at 75 moves or fivefold repetition, so use CanClaimDraw for
// the claimable versions. Fusion ends at 50 moves or threefold, with no claim.
func (b *Board) Outcome() (Outcome, bool) {
	draw := func(t Termination) (Outcome, bool) { return Outcome{Termination: t, Draw: true}, true }
	if !b.hasLegalMove() {
		if b.pos.inCheck() {
			return Outcome{Termination: Checkmate, Winner: b.pos.turn ^ 1}, true
		}
		return draw(Stalemate)
	}
	if b.IsInsufficientMaterial() {
		return draw(InsufficientMaterial)
	}
	if b.pos.fusion {
		if b.pos.half >= 100 {
			return draw(FiftyMoves)
		}
		if b.IsRepetition(3) {
			return draw(ThreefoldRepetition)
		}
		return Outcome{}, false
	}
	if b.pos.half >= 150 {
		return draw(SeventyFiveMoves)
	}
	if b.IsRepetition(5) {
		return draw(FivefoldRepetition)
	}
	return Outcome{}, false
}

// IsGameOver reports whether Outcome has a result.
func (b *Board) IsGameOver() bool { _, over := b.Outcome(); return over }

// Result is the PGN result, "*" while the game is running.
func (b *Board) Result() string {
	if o, over := b.Outcome(); over {
		return o.Result()
	}
	return "*"
}

// Perft counts leaf positions at depth, the standard move generator test.
func (b *Board) Perft(depth int) uint64 {
	if depth <= 0 {
		return 1
	}
	bufs := make([][]Move, depth+1)
	for i := range bufs {
		bufs[i] = make([]Move, 0, 256)
	}
	return b.pos.perft(depth, bufs)
}
