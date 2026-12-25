package fusor

import "math/bits"

// pieceValue is the exchange value used for move ordering and fused stacks.
var pieceValue = [7]int16{0, 0, 950, 500, 330, 320, 100}

var (
	matMG    = [7]int32{0, 0, 960, 480, 335, 325, 88}
	matEG    = [7]int32{0, 0, 950, 520, 325, 300, 118}
	phaseOf  = [7]int32{0, 0, 4, 2, 1, 1, 0}
	pst      [2][2][7][64]int32 // [mg/eg][color][part][square]
	passMask [2][64]uint64
	fileMask [8]uint64
	adjFiles [8]uint64
	passedMG = [8]int32{0, 2, 4, 10, 25, 50, 90, 0}
	passedEG = [8]int32{0, 8, 14, 30, 58, 105, 170, 0}
)

func init() {
	for f := 0; f < 8; f++ {
		fileMask[f] = fileA << f
	}
	for f := 0; f < 8; f++ {
		if f > 0 {
			adjFiles[f] |= fileMask[f-1]
		}
		if f < 7 {
			adjFiles[f] |= fileMask[f+1]
		}
	}
	// Piece-square values are generated from simple ideas rather than a table:
	// centralise, advance, keep the king home until the endgame.
	for sq := 0; sq < 64; sq++ {
		f, r := int32(sq&7), int32(sq>>3)
		fc, rc := min(f, 7-f), min(r, 7-r)
		center := fc + rc // 0 corner .. 6 centre
		var mg, eg [7]int32
		mg[Pawn] = r*3 + []int32{-4, 0, 3, 14}[fc]*min(r, 4)/2 - b2i(r == 1 && fc >= 3)*14
		eg[Pawn] = (r - 1) * 9
		mg[Knight] = center*9 - 34 - b2i(r == 0)*10
		eg[Knight] = center*7 - 26
		mg[Bishop] = center*4 - 10 - b2i(r == 0)*12
		eg[Bishop] = center*3 - 8
		mg[Rook] = fc*3 - 5 + b2i(r == 6)*18
		eg[Rook] = b2i(r == 6)*12 + r
		mg[Queen] = center*2 - 5 - b2i(r > 1 && r < 5)*3
		eg[Queen] = center*6 - 18
		mg[King] = -r*22 + []int32{18, 26, 2, -8}[fc]
		eg[King] = center*11 - 36
		for p := King; p <= Pawn; p++ {
			pst[0][White][p][sq] = mg[p] + matMG[p]
			pst[1][White][p][sq] = eg[p] + matEG[p]
			pst[0][Black][p][sq^56] = mg[p] + matMG[p]
			pst[1][Black][p][sq^56] = eg[p] + matEG[p]
		}
		for rr := 0; rr < 8; rr++ {
			cols := fileMask[f] | adjFiles[f]
			if rr > int(r) {
				passMask[White][sq] |= cols & (rank1 << (8 * rr))
			}
			if rr < int(r) {
				passMask[Black][sq] |= cols & (rank1 << (8 * rr))
			}
		}
	}
}

func b2i(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

// evaluate returns a static score in centipawns for the side to move.
func (p *position) evaluate() int {
	var mg, eg, phase int32
	occ := p.occ()
	for c := White; c <= Black; c++ {
		var m, e int32
		own := p.col[c]
		ownPawns, theirPawns := own&p.part[Pawn], p.col[c^1]&p.part[Pawn]
		ring := kingAtt[p.king[c^1]&63]
		pawnGuard := pawnAttacks(theirPawns, c^1)
		var danger int32
		for b := own; b != 0; b &= b - 1 {
			sq := bits.TrailingZeros64(b)
			var att uint64
			for q := p.sq[sq].Parts(); q != 0; q >>= 3 {
				x := Part(q & 7)
				m += pst[0][c][x][sq]
				e += pst[1][c][x][sq]
				phase += phaseOf[x]
				switch x {
				case Knight:
					att |= knightAtt[sq]
				case Bishop:
					att |= bishopAtt(sq, occ)
				case Rook:
					a := rookAtt(sq, occ)
					att |= a
					if fileMask[sq&7]&ownPawns == 0 {
						m += 12
						if fileMask[sq&7]&theirPawns == 0 {
							m += 14
						}
					}
				case Queen:
					att |= bishopAtt(sq, occ) | rookAtt(sq, occ)
				case Pawn:
					if passMask[c][sq]&theirPawns == 0 {
						r := sq >> 3
						if c == Black {
							r = 7 - r
						}
						m += passedMG[r&7]
						e += passedEG[r&7]
					}
					if adjFiles[sq&7]&ownPawns == 0 {
						m -= 10
						e -= 12
					}
				}
			}
			if att != 0 {
				mob := int32(bits.OnesCount64(att &^ own &^ pawnGuard))
				m += mob * 4
				e += mob * 4
				if n := bits.OnesCount64(att & ring); n > 0 {
					danger += int32(8 + 6*n)
				}
			}
		}
		if danger > 20 {
			m += danger * danger / 64
		}
		if bits.OnesCount64(own&p.part[Bishop]) >= 2 {
			m += 25
			e += 45
		}
		for f := 0; f < 8; f++ {
			if n := bits.OnesCount64(ownPawns & fileMask[f]); n > 1 {
				m -= int32(n-1) * 8
				e -= int32(n-1) * 18
			}
		}
		k := int(p.king[c]) & 63
		m += int32(bits.OnesCount64(kingAtt[k]&ownPawns)) * 11
		if (fileMask[k&7]|adjFiles[k&7])&ownPawns == 0 {
			m -= 25
		}
		if c == Black {
			m, e = -m, -e
		}
		mg += m
		eg += e
	}
	phase = min(phase, 24)
	s := (mg*phase + eg*(24-phase)) / 24
	if p.part[Pawn] == 0 && phase <= 2 && !p.fusion {
		s /= 4 // a lone minor piece cannot win
	}
	if p.turn == Black {
		s = -s
	}
	return int(s) + 10
}

func pawnAttacks(pawns uint64, c Color) uint64 {
	if c == White {
		return pawns&^fileA<<7 | pawns&^fileH<<9
	}
	return pawns&^fileA>>9 | pawns&^fileH>>7
}
