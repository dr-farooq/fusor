package fusor

import "strings"

// Color is the side a piece belongs to.
type Color uint8

const (
	White Color = 0
	Black Color = 1
)

// Other returns the opposite color.
func (c Color) Other() Color { return c ^ 1 }

func (c Color) String() string {
	if c == White {
		return "white"
	}
	return "black"
}

// Part is one basic chess unit. An ordinary piece is a single Part; a fused
// piece holds two or three.
type Part uint8

const (
	NoPart Part = iota
	King
	Queen
	Rook
	Bishop
	Knight
	Pawn
)

const partLetters = "?KQRBNP"

func (p Part) String() string {
	if p == NoPart || p > Pawn {
		return ""
	}
	return partLetters[p : p+1]
}

func partFromLetter(c byte) Part {
	switch c | 0x20 {
	case 'k':
		return King
	case 'q':
		return Queen
	case 'r':
		return Rook
	case 'b':
		return Bishop
	case 'n':
		return Knight
	case 'p':
		return Pawn
	}
	return NoPart
}

// MaxFusion is the most parts one piece may hold.
const MaxFusion = 3

// Parts is a sorted multiset of up to three Part values, packed 3 bits each.
// The zero value is empty. Because it is canonical, == compares contents.
type Parts uint16

// MakeParts builds a canonical Parts value. Parts beyond the third are ignored.
func MakeParts(ps ...Part) Parts {
	var a [MaxFusion]Part
	n := 0
	for _, p := range ps {
		if p == NoPart || p > Pawn || n == MaxFusion {
			continue
		}
		i := n
		for i > 0 && a[i-1] > p {
			a[i] = a[i-1]
			i--
		}
		a[i] = p
		n++
	}
	return Parts(a[0]) | Parts(a[1])<<3 | Parts(a[2])<<6
}

// List returns the individual parts in canonical order (K Q R B N P).
func (p Parts) List() []Part {
	out := make([]Part, 0, MaxFusion)
	for ; p != 0; p >>= 3 {
		out = append(out, Part(p&7))
	}
	return out
}

// Len is the number of parts.
func (p Parts) Len() int { return int(partInfo[p&511].n) }

// Has reports whether x is one of the parts.
func (p Parts) Has(x Part) bool { return partInfo[p&511].mask&(1<<x) != 0 }

func (p Parts) String() string {
	var sb strings.Builder
	for ; p != 0; p >>= 3 {
		sb.WriteString(Part(p & 7).String())
	}
	return sb.String()
}

func (p Parts) plus(q Parts) Parts {
	var a [2 * MaxFusion]Part
	n := 0
	for ; p != 0; p >>= 3 {
		a[n] = Part(p & 7)
		n++
	}
	for ; q != 0; q >>= 3 {
		a[n] = Part(q & 7)
		n++
	}
	return MakeParts(a[:n]...)
}

func (p Parts) minus(q Parts) Parts {
	var a [MaxFusion]Part
	n := 0
	for ; p != 0; p >>= 3 {
		x := p & 7
		if q != 0 && x == q&7 {
			q >>= 3
			continue
		}
		a[n] = Part(x)
		n++
	}
	return MakeParts(a[:n]...)
}

type partsInfo struct {
	mask    uint8 // bit (1<<Part) for each part present
	n       uint8
	val     int16   // material, centipawns
	subsets []Parts // distinct non-empty sub-multisets
}

var partInfo [512]partsInfo

func init() {
	for a := NoPart; a <= Pawn; a++ {
		for b := NoPart; b <= Pawn; b++ {
			for c := NoPart; c <= Pawn; c++ {
				p := MakeParts(a, b, c)
				in := &partInfo[p]
				if p == 0 || in.n != 0 {
					continue
				}
				list := p.List()
				in.n = uint8(len(list))
				for _, x := range list {
					in.mask |= 1 << x
					in.val += pieceValue[x]
				}
				seen := map[Parts]bool{}
				for m := 1; m < 1<<len(list); m++ {
					var sub []Part
					for i, x := range list {
						if m>>i&1 == 1 {
							sub = append(sub, x)
						}
					}
					if s := MakeParts(sub...); !seen[s] {
						seen[s] = true
						in.subsets = append(in.subsets, s)
					}
				}
			}
		}
	}
}

// Piece is a colored piece, possibly fused. The zero value means "empty".
type Piece uint16

// NewPiece builds a piece from a color and its parts.
func NewPiece(c Color, ps ...Part) Piece { return makePiece(c, MakeParts(ps...)) }

func makePiece(c Color, p Parts) Piece {
	if p == 0 {
		return 0
	}
	return Piece(c)<<9 | Piece(p)
}

func (p Piece) Color() Color  { return Color(p >> 9) }
func (p Piece) Parts() Parts  { return Parts(p & 511) }
func (p Piece) IsFused() bool { return p&511 > 7 }

// Symbol is the FEN symbol: "N", "n", or "(RB)" / "(rb)" for a fused piece.
func (p Piece) Symbol() string {
	if p == 0 {
		return "."
	}
	s := p.Parts().String()
	if p.Color() == Black {
		s = strings.ToLower(s)
	}
	if p.IsFused() {
		return "(" + s + ")"
	}
	return s
}

func (p Piece) String() string { return p.Symbol() }

// Square numbers run a1=0, b1=1, ... h8=63.
type Square int8

// NoSquare marks the absence of a square.
const NoSquare Square = -1

// ParseSquare reads "e4".
func ParseSquare(s string) (Square, bool) {
	if len(s) != 2 || s[0] < 'a' || s[0] > 'h' || s[1] < '1' || s[1] > '8' {
		return NoSquare, false
	}
	return Square(s[1]-'1')*8 + Square(s[0]-'a'), true
}

func (s Square) File() int { return int(s) & 7 }
func (s Square) Rank() int { return int(s) >> 3 }
func (s Square) String() string {
	if s < 0 || s > 63 {
		return "-"
	}
	return string([]byte{'a' + byte(s&7), '1' + byte(s>>3)})
}
