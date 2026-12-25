package fusor

import "math/bits"

const (
	fileA uint64 = 0x0101010101010101
	fileH uint64 = fileA << 7
	rank1 uint64 = 0xff
	rank8 uint64 = rank1 << 56
)

type magic struct {
	mask, mul uint64
	shift     uint8
	off       uint32
}

var (
	knightAtt, kingAtt [64]uint64
	pawnAtt            [2][64]uint64
	between, line      [64][64]uint64
	rookM, bishopM     [64]magic
	slideTable         [102400 + 5248]uint64
)

var orthoDirs = [4][2]int{{0, 1}, {0, -1}, {1, 0}, {-1, 0}}
var diagDirs = [4][2]int{{1, 1}, {1, -1}, {-1, 1}, {-1, -1}}

func slowRay(sq int, occ uint64, d [2]int, inner bool) (a uint64) {
	f, r := sq&7+d[0], sq>>3+d[1]
	for f >= 0 && f < 8 && r >= 0 && r < 8 {
		nf, nr := f+d[0], r+d[1]
		if inner && (nf < 0 || nf > 7 || nr < 0 || nr > 7) {
			break
		}
		b := uint64(1) << (r*8 + f)
		a |= b
		if occ&b != 0 {
			break
		}
		f, r = nf, nr
	}
	return
}

func init() {
	off := uint32(0)
	fill := func(tab *[64]magic, muls *[64]uint64, dirs [4][2]int) {
		for sq := 0; sq < 64; sq++ {
			var mask uint64
			for _, d := range dirs {
				mask |= slowRay(sq, 0, d, true)
			}
			n := bits.OnesCount64(mask)
			m := magic{mask, muls[sq], uint8(64 - n), off}
			tab[sq] = m
			for s := uint64(0); ; {
				var a uint64
				for _, d := range dirs {
					a |= slowRay(sq, s, d, false)
				}
				slideTable[off+uint32(s*m.mul>>m.shift)] = a
				if s = (s - mask) & mask; s == 0 {
					break
				}
			}
			off += 1 << n
		}
	}
	fill(&rookM, &rookMagics, orthoDirs)
	fill(&bishopM, &bishopMagics, diagDirs)

	set := func(sq, df, dr int) uint64 {
		f, r := sq&7+df, sq>>3+dr
		if f < 0 || f > 7 || r < 0 || r > 7 {
			return 0
		}
		return 1 << (r*8 + f)
	}
	for sq := 0; sq < 64; sq++ {
		for _, d := range [8][2]int{{1, 2}, {2, 1}, {2, -1}, {1, -2}, {-1, -2}, {-2, -1}, {-2, 1}, {-1, 2}} {
			knightAtt[sq] |= set(sq, d[0], d[1])
		}
		for _, d := range append(orthoDirs[:], diagDirs[:]...) {
			kingAtt[sq] |= set(sq, d[0], d[1])
			back := slowRay(sq, 0, [2]int{-d[0], -d[1]}, false)
			fwd := slowRay(sq, 0, d, false)
			for b := fwd; b != 0; b &= b - 1 {
				t := bits.TrailingZeros64(b)
				line[sq][t] = fwd | back | 1<<sq
				between[sq][t] = slowRay(sq, 1<<t, d, false) &^ (1 << t)
			}
		}
		pawnAtt[White][sq] = set(sq, -1, 1) | set(sq, 1, 1)
		pawnAtt[Black][sq] = set(sq, -1, -1) | set(sq, 1, -1)
	}
}

func rookAtt(sq int, occ uint64) uint64 {
	m := &rookM[sq&63]
	return slideTable[m.off+uint32((occ&m.mask)*m.mul>>(m.shift&63))]
}

func bishopAtt(sq int, occ uint64) uint64 {
	m := &bishopM[sq&63]
	return slideTable[m.off+uint32((occ&m.mask)*m.mul>>(m.shift&63))]
}
