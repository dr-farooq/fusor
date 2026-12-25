package fusor

import (
	"fmt"
	"strings"
)

// SAN returns standard algebraic notation for a legal move: "Nf3", "exd5",
// "O-O", "e8=Q#".
//
// Fusion adds two rules. "&" in place of "x" means the piece fuses with a friend
// ("N&c3"). A move by a fused piece names the parts that travel and the full
// origin square ("RBa1xd4"; "Ra1d4" sends only the rook and leaves the rest).
func (b *Board) SAN(m Move) string { return b.san(m, b.LegalMoves()) }

func (b *Board) san(m Move, legal []Move) string {
	s := b.sanBody(m, legal)
	q := Board{pos: b.pos}
	q.pos.make(m)
	if q.pos.inCheck() {
		if q.hasLegalMove() {
			return s + "+"
		}
		return s + "#"
	}
	return s
}

func (b *Board) sanBody(m Move, legal []Move) string {
	from, to := m.From(), m.To()
	if m.IsCastling() {
		if to > from {
			return "O-O"
		}
		return "O-O-O"
	}
	sep := ""
	if b.IsFuse(m) {
		sep = "&"
	} else if b.IsCapture(m) {
		sep = "x"
	}
	promo := ""
	if q := m.Promotion(); q != NoPart {
		promo = "=" + q.String()
	}
	src := b.pos.sq[from]
	if src.IsFused() {
		s := m.Moving().String() + from.String() + sep + to.String() + promo
		if m.IsEnPassant() {
			s += "e.p."
		}
		return s
	}
	if src.Parts().Has(Pawn) {
		if sep == "" {
			return to.String() + promo
		}
		return from.String()[:1] + sep + to.String() + promo
	}
	// Disambiguate against other unfused pieces of the same kind.
	var other, sameFile, sameRank bool
	for _, x := range legal {
		if x.To() == to && x.From() != from && b.pos.sq[x.From()] == src {
			other = true
			sameFile = sameFile || x.From().File() == from.File()
			sameRank = sameRank || x.From().Rank() == from.Rank()
		}
	}
	dis := ""
	if other {
		switch o := from.String(); {
		case !sameFile:
			dis = o[:1]
		case !sameRank:
			dis = o[1:]
		default:
			dis = o
		}
	}
	return src.Parts().String() + dis + sep + to.String() + promo
}

// ParseSAN reads algebraic notation and checks legality. It tolerates missing or
// extra check marks, "0-0", over-specified origins and trailing "!?".
func (b *Board) ParseSAN(san string) (Move, error) {
	s := strings.TrimRight(strings.TrimSpace(san), "+#!?")
	ep := strings.HasSuffix(s, "e.p.")
	s = strings.TrimSpace(strings.TrimSuffix(s, "e.p."))
	invalid := func() (Move, error) { return NoMove, fmt.Errorf("%w: %q", ErrInvalidMove, san) }
	var buf [256]Move
	legal := b.pos.gen(buf[:0], false)

	if c := strings.ReplaceAll(s, "0", "O"); c == "O-O" || c == "O-O-O" {
		for _, m := range legal {
			if m.IsCastling() && (m.To() > m.From()) == (c == "O-O") {
				return m, nil
			}
		}
		return NoMove, fmt.Errorf("%w: %s in %s", ErrIllegalMove, san, b.FEN())
	}

	promo := NoPart
	if i := strings.IndexByte(s, '='); i >= 0 {
		if len(s) != i+2 {
			return invalid()
		}
		if promo = partFromLetter(s[i+1]); promo == NoPart || promo == King {
			return invalid()
		}
		s = s[:i]
	} else if n := len(s); n > 2 && s[n-1] >= 'A' && s[n-1] <= 'Z' { // "e8Q"
		if promo = partFromLetter(s[n-1]); promo == NoPart || promo == King {
			return invalid()
		}
		s = s[:n-1]
	}

	var ps []Part
	i := 0
	for i < len(s) && s[i] >= 'A' && s[i] <= 'Z' {
		x := partFromLetter(s[i])
		if x == NoPart || len(ps) == MaxFusion {
			return invalid()
		}
		ps = append(ps, x)
		i++
	}
	if len(ps) == 0 {
		ps = append(ps, Pawn)
	}
	want := MakeParts(ps...)
	rest := strings.ReplaceAll(s[i:], "-", "")
	var fuse, capture bool
	if j := strings.IndexAny(rest, "x&:"); j >= 0 {
		fuse, capture = rest[j] == '&', rest[j] != '&'
		rest = rest[:j] + rest[j+1:]
	}
	if len(rest) < 2 {
		return invalid()
	}
	to, ok := ParseSquare(rest[len(rest)-2:])
	if !ok {
		return invalid()
	}
	file, rank := -1, -1
	origin := rest[:len(rest)-2]
	for _, c := range []byte(origin) {
		switch {
		case c >= 'a' && c <= 'h' && file < 0 && rank < 0:
			file = int(c - 'a')
		case c >= '1' && c <= '8' && rank < 0:
			rank = int(c - '1')
		default:
			return invalid()
		}
	}

	found := NoMove
	for _, m := range legal {
		if m.To() != to || m.Moving() != want || m.Promotion() != promo || m.IsCastling() ||
			file >= 0 && m.From().File() != file || rank >= 0 && m.From().Rank() != rank {
			continue
		}
		if b.pos.fusion {
			// Fused movers must be written with their origin square, and the
			// fuse and en passant marks distinguish otherwise equal moves.
			if b.pos.sq[m.From()].IsFused() && (file < 0 || rank < 0 || m.IsEnPassant() != ep) {
				continue
			}
			if b.IsFuse(m) != fuse {
				continue
			}
		}
		// "Bxe4" when nothing stands on e4 is a transcription error worth hearing about.
		if capture && !b.IsCapture(m) || fuse && !b.pos.fusion {
			continue
		}
		if found != NoMove {
			return NoMove, fmt.Errorf("%w: %s in %s", ErrAmbiguousMove, san, b.FEN())
		}
		found = m
	}
	if found == NoMove {
		return NoMove, fmt.Errorf("%w: %s in %s", ErrIllegalMove, san, b.FEN())
	}
	return found, nil
}

// PushSAN parses and plays a SAN move.
func (b *Board) PushSAN(s string) (Move, error) {
	m, err := b.ParseSAN(s)
	if err == nil {
		b.push(m)
	}
	return m, err
}

// VariationSAN formats a line with move numbers: "1. e4 e5 2. Nf3".
func (b *Board) VariationSAN(line []Move) string {
	q := Board{pos: b.pos}
	var sb strings.Builder
	for i, m := range line {
		if i > 0 {
			sb.WriteByte(' ')
		}
		if q.pos.turn == White {
			fmt.Fprintf(&sb, "%d. ", q.pos.full)
		} else if i == 0 {
			fmt.Fprintf(&sb, "%d... ", q.pos.full)
		}
		sb.WriteString(q.SAN(m))
		q.pos.make(m)
	}
	return sb.String()
}
