package fusor

import "math/bits"

// position is the copyable core state. Search uses copy-make on it directly.
type position struct {
	col    [2]uint64
	part   [7]uint64 // squares holding at least one of each Part
	n2, n3 uint64    // squares holding >=2 and >=3 parts
	hash   uint64
	sq     [64]Piece
	half   uint16
	full   uint16
	king   [2]int8
	ep     int8
	castle uint8 // 1=K 2=Q 4=k 8=q
	turn   Color
	fusion bool
}

var (
	zob       [1024][64]uint64
	zobEP     [64]uint64
	zobCastle [16]uint64
	zobTurn   uint64
	castleClr [64]uint8
)

func init() {
	s := uint64(0x46555330)
	next := func() uint64 { // splitmix64
		s += 0x9E3779B97F4A7C15
		z := s
		z = (z ^ z>>30) * 0xBF58476D1CE4E5B9
		z = (z ^ z>>27) * 0x94D049BB133111EB
		return z ^ z>>31
	}
	for i := range zob {
		for j := range zob[i] {
			zob[i][j] = next()
		}
	}
	for i := range zobEP {
		zobEP[i] = next()
	}
	for i := range zobCastle {
		zobCastle[i] = next()
	}
	zobTurn = next()
	castleClr[4], castleClr[60] = 3, 12
	castleClr[7], castleClr[0] = 1, 2
	castleClr[63], castleClr[56] = 4, 8
}

func (p *position) occ() uint64 { return p.col[0] | p.col[1] }

func (p *position) put(sq int, pc Piece) {
	if pc == 0 {
		return
	}
	b := uint64(1) << sq
	p.sq[sq] = pc
	p.hash ^= zob[pc&1023][sq]
	p.col[pc>>9&1] |= b
	q := pc.Parts()
	n := 0
	for ; q != 0; q >>= 3 {
		p.part[q&7%7] |= b
		n++
	}
	if n >= 2 {
		p.n2 |= b
	}
	if n >= 3 {
		p.n3 |= b
	}
	if pc&511 == Piece(King) {
		p.king[pc>>9&1] = int8(sq)
	}
}

func (p *position) remove(sq int) {
	pc := p.sq[sq]
	if pc == 0 {
		return
	}
	b := ^(uint64(1) << sq)
	p.sq[sq] = 0
	p.hash ^= zob[pc&1023][sq]
	p.col[pc>>9&1] &= b
	for q := pc.Parts(); q != 0; q >>= 3 {
		p.part[q&7%7] &= b
	}
	p.n2 &= b
	p.n3 &= b
}

// attackersTo returns by's pieces attacking sq given an occupancy.
func (p *position) attackersTo(sq int, occ uint64, by Color) uint64 {
	return p.col[by&1] & (pawnAtt[by&1^1][sq]&p.part[Pawn] |
		knightAtt[sq]&p.part[Knight] |
		kingAtt[sq]&p.part[King] |
		rookAtt(sq, occ)&(p.part[Rook]|p.part[Queen]) |
		bishopAtt(sq, occ)&(p.part[Bishop]|p.part[Queen]))
}

func (p *position) attacked(sq int, occ uint64, by Color) bool {
	c := p.col[by&1]
	if c&(pawnAtt[by&1^1][sq]&p.part[Pawn]|knightAtt[sq]&p.part[Knight]|kingAtt[sq]&p.part[King]) != 0 {
		return true
	}
	return c&(p.part[Rook]|p.part[Queen])&rookAtt(sq, occ) != 0 ||
		c&(p.part[Bishop]|p.part[Queen])&bishopAtt(sq, occ) != 0
}

func (p *position) inCheck() bool {
	return p.attacked(int(p.king[p.turn]), p.occ(), p.turn^1)
}

// make applies a legal move in place.
func (p *position) make(m Move) {
	from, to := int(m&63), int(m>>6&63)
	us := p.turn & 1
	moving := m.Moving()
	src, dst := p.sq[from], p.sq[to]

	if p.ep >= 0 {
		p.hash ^= zobEP[p.ep&63]
		p.ep = -1
	}
	if c := (castleClr[from] | castleClr[to]) & p.castle; c != 0 {
		p.hash ^= zobCastle[p.castle&15] ^ zobCastle[(p.castle^c)&15]
		p.castle ^= c
	}
	p.half++
	hasPawn := partInfo[moving&511].mask&(1<<Pawn) != 0
	if hasPawn || dst != 0 && dst.Color() != us {
		p.half = 0
	}

	switch {
	case m&flagCastle != 0:
		p.remove(from)
		p.put(to, src)
		rf, rt := to+1, to-1
		if to < from {
			rf, rt = to-2, to+1
		}
		r := p.sq[rf]
		p.remove(rf)
		p.put(rt, r)
	case !p.fusion:
		if dst != 0 {
			p.remove(to)
		} else if m&flagEP != 0 {
			p.remove(from&56 | to&7)
		}
		if promo := m.Promotion(); promo != NoPart {
			p.remove(from)
			p.put(to, makePiece(us, Parts(promo)))
			break
		}
		// Fast path: slide one unfused piece.
		ft := uint64(1)<<from | uint64(1)<<to
		p.sq[from], p.sq[to] = 0, src
		p.col[us] ^= ft
		p.part[moving&7%7] ^= ft
		z := &zob[src&1023]
		p.hash ^= z[from] ^ z[to]
		if moving == Parts(King) {
			p.king[us] = int8(to)
		}
	default:
		if m&flagEP != 0 {
			p.remove(from&56 | to&7)
		}
		p.remove(from)
		if rest := src.Parts().minus(moving); rest != 0 {
			p.put(from, makePiece(us, rest))
		}
		landed := moving
		if promo := m.Promotion(); promo != NoPart && promo != Pawn {
			landed = moving.minus(Parts(Pawn)).plus(Parts(promo))
		}
		if dst != 0 {
			if dst.Color() == us {
				landed = landed.plus(dst.Parts())
			}
			p.remove(to)
		}
		p.put(to, makePiece(us, landed))
	}

	if us == Black {
		p.full++
	}
	p.turn ^= 1
	p.hash ^= zobTurn

	// A pawn's double step exposes the skipped square, also when the pawn is part
	// of a fused piece. It must be a step the pawn itself could make: a rook+pawn
	// sliding two squares elsewhere does not count.
	if hasPawn && (us == White && from>>3 == 1 && to == from+16 || us == Black && from>>3 == 6 && to == from-16) {
		ep := (from + to) / 2
		if p.fusion || p.epPossible(ep) {
			p.ep = int8(ep)
			p.hash ^= zobEP[ep]
		}
	}
}

// epPossible reports whether the side to move has a legal en-passant capture on ep.
func (p *position) epPossible(ep int) bool {
	for c := pawnAtt[p.turn^1][ep] & p.part[Pawn] & p.col[p.turn]; c != 0; c &= c - 1 {
		if p.epLegal(bits.TrailingZeros64(c), ep, true) {
			return true
		}
	}
	return false
}

// epLegal tests king safety after an en-passant capture. whole means nothing
// stays behind on the origin square.
func (p *position) epLegal(from, ep int, whole bool) bool {
	us := p.turn
	capBit := uint64(1) << (from&56 | ep&7)
	occ := p.occ()&^capBit | 1<<ep
	if whole {
		occ &^= 1 << from
	}
	return p.attackersTo(int(p.king[us]), occ, us^1)&^capBit == 0
}

func (p *position) makeNull() {
	if p.ep >= 0 {
		p.hash ^= zobEP[p.ep&63]
		p.ep = -1
	}
	p.turn ^= 1
	p.hash ^= zobTurn
	p.half++
}
