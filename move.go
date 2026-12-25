package fusor

import "strings"

// Move packs a move into 32 bits: origin, destination, which parts travel, the
// promotion choice and special-move flags. Moves are comparable with ==.
type Move uint32

const (
	flagEP     Move = 1 << 24
	flagCastle Move = 1 << 25
	flagSplit  Move = 1 << 26
)

// NoMove is the zero Move.
const NoMove Move = 0

func newMove(from, to int, moving Parts, promo Part) Move {
	return Move(from) | Move(to)<<6 | Move(moving)<<12 | Move(promo)<<21
}

func (m Move) From() Square      { return Square(m & 63) }
func (m Move) To() Square        { return Square(m >> 6 & 63) }
func (m Move) Moving() Parts     { return Parts(m >> 12 & 511) }
func (m Move) Promotion() Part   { return Part(m >> 21 & 7) }
func (m Move) IsEnPassant() bool { return m&flagEP != 0 }
func (m Move) IsCastling() bool  { return m&flagCastle != 0 }

// IsSplit reports whether some parts stay behind on the origin square.
func (m Move) IsSplit() bool { return m&flagSplit != 0 }

// String is the UCI form: "e2e4", "e7e8q". Fusion adds three things: a split
// names the parts that leave ("a1d4/r"), "e7e8p" reaches the last rank and
// stays a pawn, and "ep" marks en passant by a whole fused stack ("e5d6ep").
func (m Move) String() string {
	if m == NoMove {
		return "0000"
	}
	s := m.From().String() + m.To().String() + strings.ToLower(m.Promotion().String())
	if m.IsSplit() {
		s += "/" + strings.ToLower(m.Moving().String())
	}
	if m.IsEnPassant() && m.Moving() > 7 {
		s += "ep"
	}
	return s
}

// UCI is an alias for String.
func (m Move) UCI() string { return m.String() }
