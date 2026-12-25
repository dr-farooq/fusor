package fusor

import "math/bits"

type genCtx struct {
	k         int
	occ       uint64
	checkMask uint64 // squares that resolve check (all ones when not in check)
	pinned    uint64
	checkers  uint64
}

func (p *position) context() (c genCtx) {
	us, them := p.turn&1, p.turn&1^1
	c.k = int(p.king[us]) & 63
	c.occ = p.occ()
	c.checkers = p.attackersTo(c.k, c.occ, them)
	c.checkMask = ^uint64(0)
	if c.checkers != 0 {
		c.checkMask = c.checkers | between[c.k][bits.TrailingZeros64(c.checkers)]
	}
	snipers := p.col[them] & (rookAtt(c.k, 0)&(p.part[Rook]|p.part[Queen]) |
		bishopAtt(c.k, 0)&(p.part[Bishop]|p.part[Queen]))
	for ; snipers != 0; snipers &= snipers - 1 {
		b := between[c.k][bits.TrailingZeros64(snipers)] & c.occ
		if b != 0 && b&(b-1) == 0 {
			c.pinned |= b & p.col[us]
		}
	}
	return
}

// gen appends all legal moves, or only captures and promotions when noisy.
func (p *position) gen(ml []Move, noisy bool) []Move {
	c := p.context()
	us, them := p.turn&1, p.turn&1^1

	allowed := ^p.col[us]
	if noisy {
		allowed = p.col[them]
	}
	for t := kingAtt[c.k] & allowed; t != 0; t &= t - 1 {
		to := bits.TrailingZeros64(t)
		if !p.attacked(to, c.occ&^(1<<c.k), them) {
			ml = append(ml, newMove(c.k, to, Parts(King), 0))
		}
	}
	if c.checkers&(c.checkers-1) != 0 {
		return ml // double check: only the king can move
	}
	if c.checkers == 0 && !noisy && p.castle != 0 {
		ml = p.genCastling(ml, &c)
	}
	if p.fusion {
		return p.genFusion(ml, &c, noisy)
	}
	return p.genStandard(ml, &c, noisy)
}

func (p *position) genCastling(ml []Move, c *genCtx) []Move {
	us, them := p.turn&1, p.turn&1^1
	home := int(us) * 56
	if c.k != home+4 {
		return ml
	}
	rooks := p.col[us] & p.part[Rook]
	if p.castle>>(2*us)&1 != 0 && rooks>>(home+7)&1 != 0 && c.occ>>(home+5)&3 == 0 &&
		!p.attacked(home+5, c.occ, them) && !p.attacked(home+6, c.occ, them) {
		ml = append(ml, newMove(c.k, home+6, Parts(King), 0)|flagCastle)
	}
	if p.castle>>(2*us)&2 != 0 && rooks>>home&1 != 0 && c.occ>>(home+1)&7 == 0 &&
		!p.attacked(home+3, c.occ, them) && !p.attacked(home+2, c.occ, them) {
		ml = append(ml, newMove(c.k, home+2, Parts(King), 0)|flagCastle)
	}
	return ml
}

func (p *position) genStandard(ml []Move, c *genCtx, noisy bool) []Move {
	us, them := p.turn&1, p.turn&1^1
	own, enemy := p.col[us], p.col[them]
	allowed := c.checkMask &^ own
	if noisy {
		allowed &= enemy
	}

	for b := own & p.part[Knight] &^ c.pinned; b != 0; b &= b - 1 {
		from := bits.TrailingZeros64(b)
		for t := knightAtt[from] & allowed; t != 0; t &= t - 1 {
			ml = append(ml, newMove(from, bits.TrailingZeros64(t), Parts(Knight), 0))
		}
	}
	for b := own & (p.part[Bishop] | p.part[Rook] | p.part[Queen]); b != 0; b &= b - 1 {
		from := bits.TrailingZeros64(b)
		pt := Parts(p.sq[from] & 7)
		var t uint64
		if pt != Parts(Bishop) {
			t = rookAtt(from, c.occ)
		}
		if pt != Parts(Rook) {
			t |= bishopAtt(from, c.occ)
		}
		t &= allowed
		if c.pinned>>from&1 != 0 {
			t &= line[c.k][from]
		}
		for ; t != 0; t &= t - 1 {
			ml = append(ml, newMove(from, bits.TrailingZeros64(t), pt, 0))
		}
	}

	pawns := own & p.part[Pawn]
	empty := ^c.occ
	var one, two, capL, capR uint64
	var d1, dL, dR int
	if us == White {
		one = pawns << 8 & empty
		two = one & (rank1 << 16) << 8 & empty
		capL, capR = pawns&^fileA<<7, pawns&^fileH<<9
		d1, dL, dR = 8, 7, 9
	} else {
		one = pawns >> 8 & empty
		two = one & (rank1 << 40) >> 8 & empty
		capL, capR = pawns&^fileA>>9, pawns&^fileH>>7
		d1, dL, dR = -8, -9, -7
	}
	if noisy {
		one &= rank1 | rank8
		two = 0
	}
	add := func(ml []Move, t uint64, d int) []Move {
		for ; t != 0; t &= t - 1 {
			to := bits.TrailingZeros64(t)
			from := to - d
			if c.pinned>>(from&63)&1 != 0 && line[c.k][from&63]>>to&1 == 0 {
				continue
			}
			if uint64(1)<<to&(rank1|rank8) != 0 {
				for q := Queen; q <= Knight; q++ {
					ml = append(ml, newMove(from, to, Parts(Pawn), q))
				}
			} else {
				ml = append(ml, newMove(from, to, Parts(Pawn), 0))
			}
		}
		return ml
	}
	ml = add(ml, one&c.checkMask, d1)
	ml = add(ml, two&c.checkMask, 2*d1)
	ml = add(ml, capL&enemy&c.checkMask, dL)
	ml = add(ml, capR&enemy&c.checkMask, dR)
	if p.ep >= 0 {
		ep := int(p.ep)
		for b := pawnAtt[them][ep] & pawns; b != 0; b &= b - 1 {
			if from := bits.TrailingZeros64(b); p.epLegal(from, ep, true) {
				ml = append(ml, newMove(from, ep, Parts(Pawn), 0)|flagEP)
			}
		}
	}
	return ml
}

// genFusion handles pieces that may hold several parts. Any non-empty subset of
// a piece may travel; whatever stays keeps blocking, so a pin only restrains a
// piece that leaves completely.
func (p *position) genFusion(ml []Move, c *genCtx, noisy bool) []Move {
	us, them := p.turn&1, p.turn&1^1
	own, enemy := p.col[us], p.col[them]
	open := c.checkMask &^ own
	var fuse [MaxFusion + 1]uint64
	if noisy {
		open &= enemy
	} else {
		fuse[1] = c.checkMask & own &^ p.part[King] &^ p.n3
		fuse[2] = c.checkMask & own &^ p.part[King] &^ p.n2
	}
	last := rank8
	if us == Black {
		last = rank1
	}

	for b := own &^ p.part[King]; b != 0; b &= b - 1 {
		from := bits.TrailingZeros64(b)
		parts := p.sq[from].Parts()
		in := &partInfo[parts&511]
		var att [8]uint64
		if in.mask&(1<<Rook|1<<Queen) != 0 {
			att[Rook] = rookAtt(from, c.occ)
		}
		if in.mask&(1<<Bishop|1<<Queen) != 0 {
			att[Bishop] = bishopAtt(from, c.occ)
		}
		att[Queen] = att[Rook] | att[Bishop]
		att[Knight] = knightAtt[from]
		if in.mask&(1<<Pawn) != 0 {
			att[Pawn] = pawnAtt[us][from]&c.occ | p.pawnPushes(from, us, c.occ)
		}
		for _, s := range in.subsets {
			var t uint64
			for q := s; q != 0; q >>= 3 {
				t |= att[q&7]
			}
			si := &partInfo[s&511]
			hasPawn := si.mask&(1<<Pawn) != 0
			var flag Move
			if s != parts {
				flag = flagSplit
			}
			dst := t & (open | fuse[si.n&3])
			if noisy && hasPawn {
				dst |= t & last & c.checkMask &^ own
			}
			if s == parts && c.pinned>>from&1 != 0 {
				dst &= line[c.k][from]
			}
			for ; dst != 0; dst &= dst - 1 {
				to := bits.TrailingZeros64(dst)
				if hasPawn && last>>to&1 != 0 {
					for q := Queen; q <= Pawn; q++ {
						ml = append(ml, newMove(from, to, s, q)|flag)
					}
				} else {
					ml = append(ml, newMove(from, to, s, 0)|flag)
				}
			}
		}
	}
	if p.ep >= 0 {
		ep := int(p.ep)
		for b := pawnAtt[them][ep] & own & p.part[Pawn]; b != 0; b &= b - 1 {
			from := bits.TrailingZeros64(b)
			parts := p.sq[from].Parts()
			for _, s := range partInfo[parts&511].subsets {
				if s.Has(Pawn) && p.epLegal(from, ep, s == parts) {
					m := newMove(from, ep, s, 0) | flagEP
					if s != parts {
						m |= flagSplit
					}
					ml = append(ml, m)
				}
			}
		}
	}
	return ml
}

func (p *position) pawnPushes(from int, us Color, occ uint64) uint64 {
	d, start := 8, 1
	if us == Black {
		d, start = -8, 6
	}
	to := from + d
	if to < 0 || to > 63 || occ>>to&1 != 0 {
		return 0
	}
	t := uint64(1) << to
	if from>>3 == start && occ>>(to+d)&1 == 0 {
		t |= 1 << (to + d)
	}
	return t
}

func (p *position) perft(depth int, bufs [][]Move) uint64 {
	ml := p.gen(bufs[depth][:0], false)
	bufs[depth] = ml
	if depth <= 1 {
		return uint64(len(ml))
	}
	var n uint64
	for _, m := range ml {
		q := *p
		q.make(m)
		n += q.perft(depth-1, bufs)
	}
	return n
}
