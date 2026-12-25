package fusor

import (
	"context"
	"fmt"
	"math"
	"math/bits"
	"time"
)

const (
	scoreInf  = 32000
	scoreMate = 31000
	mateBound = scoreMate - 512
	maxPly    = 128
)

// Limits bounds a search. Zero fields are unlimited; if all are zero the search
// runs to depth 8. Depth and Nodes give repeatable results, Time does not.
type Limits struct {
	Depth   int
	Nodes   uint64
	Time    time.Duration
	MultiPV int // number of best lines to return; default 1
}

// Score is an evaluation from the point of view of the side to move.
type Score struct {
	CP   int `json:"cp"`             // centipawns; +-10000 when Mate is set
	Mate int `json:"mate,omitempty"` // moves to mate; negative when being mated
}

func toScore(v int) Score {
	if v > mateBound {
		return Score{10000, (scoreMate - v + 1) / 2}
	}
	if v < -mateBound {
		// 0 plies means already mated, reported as -1 so Mate stays non-zero.
		return Score{-10000, min(-(scoreMate+v)/2, -1)}
	}
	return Score{CP: v}
}

// Neg flips the point of view.
func (s Score) Neg() Score { return Score{-s.CP, -s.Mate} }

// WinPercent maps the score to an expected result from 0 to 100, using the
// logistic curve Lichess fitted to real games.
func (s Score) WinPercent() float64 {
	if s.Mate > 0 {
		return 100
	}
	if s.Mate < 0 {
		return 0
	}
	return 100 / (1 + math.Exp(-0.00368208*float64(s.CP)))
}

func (s Score) String() string {
	if s.Mate != 0 {
		return fmt.Sprintf("#%d", s.Mate)
	}
	return fmt.Sprintf("%+.2f", float64(s.CP)/100)
}

// Line is one principal variation.
type Line struct {
	Score Score
	Moves []Move
	Depth int
	Nodes uint64 // total nodes searched when the line was found
}

type ttEntry struct {
	key   uint64
	move  Move
	score int16
	depth int8
	bound uint8 // 1 exact, 2 lower, 3 upper
}

// Engine is an alpha-beta searcher for both variants. It keeps a hash table
// between calls. Use one Engine per goroutine.
type Engine struct {
	tt       []ttEntry
	history  [2][64][64]int32
	killers  [maxPly + 1][2]Move
	bufs     [maxPly + 1][]Move
	scores   [maxPly + 1][]int32
	path     []uint64
	pv       [maxPly + 1][maxPly + 1]Move
	pvLen    [maxPly + 1]int
	nodes    uint64
	limit    uint64
	deadline time.Time
	ctx      context.Context
	stop     bool
	skip     []Move
}

// NewEngine allocates an engine with a hash table of about mb megabytes (0 = 16).
func NewEngine(mb int) *Engine {
	if mb <= 0 {
		mb = 16
	}
	n := mb << 20 / 16
	return newEngineEntries(1 << (bits.Len(uint(n)) - 1))
}

func newEngineEntries(n int) *Engine { return &Engine{tt: make([]ttEntry, n)} }

// Reset clears everything learned, making the next search reproducible.
func (e *Engine) Reset() {
	clear(e.tt)
	e.history = [2][64][64]int32{}
	e.killers = [maxPly + 1][2]Move{}
}

// BestMove returns the engine's choice, or NoMove if the game is over.
func (e *Engine) BestMove(b *Board, l Limits) Move {
	l.MultiPV = 1
	lines := e.Search(context.Background(), b, l)
	if len(lines) == 0 {
		return NoMove
	}
	return lines[0].Moves[0]
}

// Search returns the best lines, best first. It returns nil when there is no
// legal move. If ctx is cancelled, the best result so far is returned.
func (e *Engine) Search(ctx context.Context, b *Board, l Limits) []Line {
	legal := b.LegalMoves()
	if len(legal) == 0 {
		return nil
	}
	if l.Depth == 0 && l.Nodes == 0 && l.Time == 0 {
		l.Depth = 8
	}
	if l.Depth <= 0 || l.Depth > maxPly/2 {
		l.Depth = maxPly / 2
	}
	k := min(max(l.MultiPV, 1), len(legal))
	e.nodes, e.limit, e.stop, e.ctx = 0, l.Nodes, false, ctx
	e.deadline = time.Time{}
	if l.Time > 0 {
		e.deadline = time.Now().Add(l.Time)
	}
	e.path = e.path[:0]
	first := max(0, len(b.stack)-int(b.pos.half))
	for _, u := range b.stack[first:] {
		e.path = append(e.path, u.pos.hash)
	}

	best := []Line{{Moves: legal[:1:1], Depth: 0}}
	for d := 1; d <= l.Depth; d++ {
		var lines []Line
		e.skip = e.skip[:0]
		for i := 0; i < k; i++ {
			v := 0
			if i < len(best) && d >= 5 && abs(best[i].raw()) < 2000 {
				prev, w := best[i].raw(), 35
				for {
					lo, hi := max(prev-w, -scoreInf), min(prev+w, scoreInf)
					v = e.search(&b.pos, d, lo, hi, 0, true)
					if e.stop || v > lo && v < hi {
						break
					}
					if w *= 4; w > 1500 {
						w = scoreInf
					}
				}
			} else {
				v = e.search(&b.pos, d, -scoreInf, scoreInf, 0, true)
			}
			if e.stop || e.pvLen[0] == 0 {
				break
			}
			pv := append([]Move(nil), e.pv[0][:e.pvLen[0]]...)
			lines = append(lines, Line{toScore(v), pv, d, e.nodes})
			e.skip = append(e.skip, pv[0])
		}
		if e.stop {
			break // discard the unfinished iteration
		}
		// Later lines are searched with the earlier ones excluded, so they are
		// normally sorted already; hash noise can disturb that slightly.
		for i := 1; i < len(lines); i++ {
			for j := i; j > 0 && lines[j].raw() > lines[j-1].raw(); j-- {
				lines[j], lines[j-1] = lines[j-1], lines[j]
			}
		}
		best = lines
		if len(legal) == 1 && d >= 6 {
			break
		}
		if m := best[len(best)-1].Score.Mate; m != 0 && d >= 2*max(m, -m)+2 {
			break // a deeper search cannot shorten this mate
		}
	}
	for i := range best {
		best[i].Nodes = e.nodes
	}
	return best
}

func (l Line) raw() int {
	switch {
	case l.Score.Mate > 0:
		return scoreMate - 2*l.Score.Mate + 1
	case l.Score.Mate < 0:
		return -scoreMate - 2*l.Score.Mate
	}
	return l.Score.CP
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func (e *Engine) tick() bool {
	e.nodes++
	if e.limit != 0 && e.nodes >= e.limit {
		e.stop = true
	} else if e.nodes&2047 == 0 {
		if !e.deadline.IsZero() && time.Now().After(e.deadline) || e.ctx.Err() != nil {
			e.stop = true
		}
	}
	return e.stop
}

func (e *Engine) repeated(p *position) bool {
	n := len(e.path)
	for i := n - 2; i >= 0 && i >= n-int(p.half); i -= 2 {
		if e.path[i] == p.hash {
			return true
		}
	}
	return false
}

var lmr [64][64]int8

func init() {
	for d := 1; d < 64; d++ {
		for m := 1; m < 64; m++ {
			lmr[d][m] = int8(0.6 + math.Log(float64(d))*math.Log(float64(m))/2.2)
		}
	}
}

func (e *Engine) search(p *position, depth, alpha, beta, ply int, nullOK bool) int {
	e.pvLen[ply] = 0
	check := p.inCheck()
	if check {
		depth++
	}
	if depth <= 0 {
		return e.quiesce(p, alpha, beta, ply)
	}
	if e.tick() {
		return 0
	}
	root, pvNode := ply == 0, beta-alpha > 1
	if !root {
		if e.repeated(p) || p.half >= 100 || (&Board{pos: *p}).IsInsufficientMaterial() {
			return 0
		}
		if ply >= maxPly-1 {
			return p.evaluate()
		}
		alpha, beta = max(alpha, -scoreMate+ply), min(beta, scoreMate-ply-1)
		if alpha >= beta {
			return alpha
		}
	}

	ent := &e.tt[p.hash&uint64(len(e.tt)-1)]
	hashMove := NoMove
	if ent.key == p.hash {
		hashMove = ent.move
		if !pvNode && int(ent.depth) >= depth {
			v := fromTT(int(ent.score), ply)
			if ent.bound == 1 || ent.bound == 2 && v >= beta || ent.bound == 3 && v <= alpha {
				return v
			}
		}
	}

	static := 0
	if !check {
		static = p.evaluate()
		if !pvNode && abs(beta) < mateBound {
			if depth <= 6 && static-90*depth >= beta {
				return static
			}
			// Null move: if passing still beats beta, so will a real move.
			// Skipped without pieces, where zugzwang is common.
			big := p.col[p.turn] & (p.part[Queen] | p.part[Rook] | p.part[Bishop] | p.part[Knight])
			if nullOK && depth >= 3 && static >= beta && big != 0 {
				q := *p
				q.makeNull()
				e.path = append(e.path, p.hash)
				v := -e.search(&q, depth-3-depth/5, -beta, -beta+1, ply+1, false)
				e.path = e.path[:len(e.path)-1]
				if e.stop {
					return 0
				}
				if v >= beta {
					return min(v, mateBound)
				}
			}
		}
	}

	ml := p.gen(e.bufs[ply][:0], false)
	e.bufs[ply] = ml
	if len(ml) == 0 {
		if check {
			return -scoreMate + ply
		}
		return 0
	}
	sc := e.order(p, ml, hashMove, ply)

	best, bestMove, orig := -scoreInf, NoMove, alpha
	e.path = append(e.path, p.hash)
	searched := 0
	us := p.turn
	for i := range ml {
		m := pick(ml, sc, i)
		if root && contains(e.skip, m) {
			continue
		}
		quiet := sc[i] < orderCapture
		if quiet && !check && !pvNode && searched > 0 && best > -mateBound {
			if depth <= 4 && searched > 6+4*depth*depth || depth <= 5 && static+110+110*depth <= alpha {
				continue
			}
		}
		q := *p
		q.make(m)
		searched++
		v := 0
		if searched == 1 {
			v = -e.search(&q, depth-1, -beta, -alpha, ply+1, true)
		} else {
			r := 0
			if quiet && depth >= 3 && searched > 3 {
				r = int(lmr[min(depth, 63)][min(searched, 63)])
				if pvNode || check {
					r--
				}
				r = min(max(r, 0), depth-2)
			}
			v = -e.search(&q, depth-1-r, -alpha-1, -alpha, ply+1, true)
			if v > alpha && r > 0 {
				v = -e.search(&q, depth-1, -alpha-1, -alpha, ply+1, true)
			}
			if v > alpha && v < beta {
				v = -e.search(&q, depth-1, -beta, -alpha, ply+1, true)
			}
		}
		if e.stop {
			e.path = e.path[:len(e.path)-1]
			return 0
		}
		if v > best {
			best, bestMove = v, m
			if v > alpha {
				alpha = v
				e.pv[ply][0] = m
				n := copy(e.pv[ply][1:], e.pv[ply+1][:e.pvLen[ply+1]])
				e.pvLen[ply] = n + 1
			}
		}
		if alpha >= beta {
			if quiet {
				if e.killers[ply][0] != m {
					e.killers[ply][1] = e.killers[ply][0]
					e.killers[ply][0] = m
				}
				h := &e.history[us][m.From()][m.To()]
				if *h += int32(depth * depth); *h > 1<<19 {
					for a := range e.history {
						for b := range e.history[a] {
							for c := range e.history[a][b] {
								e.history[a][b][c] /= 2
							}
						}
					}
				}
			}
			break
		}
	}
	e.path = e.path[:len(e.path)-1]
	if searched == 0 {
		return alpha
	}
	if root && len(e.skip) > 0 {
		return best // an exclusion search must not overwrite the true best move
	}
	bound := uint8(1)
	if best >= beta {
		bound = 2
	} else if best <= orig {
		bound = 3
		if hashMove != NoMove {
			bestMove = hashMove
		}
	}
	*ent = ttEntry{p.hash, bestMove, int16(toTT(best, ply)), int8(min(depth, 127)), bound}
	return best
}

func contains(ms []Move, m Move) bool {
	for _, x := range ms {
		if x == m {
			return true
		}
	}
	return false
}

func toTT(v, ply int) int {
	if v > mateBound {
		return v + ply
	}
	if v < -mateBound {
		return v - ply
	}
	return v
}

func fromTT(v, ply int) int {
	if v > mateBound {
		return v - ply
	}
	if v < -mateBound {
		return v + ply
	}
	return v
}

func (e *Engine) quiesce(p *position, alpha, beta, ply int) int {
	e.pvLen[ply] = 0
	if e.tick() {
		return 0
	}
	if ply >= maxPly-1 {
		return p.evaluate()
	}
	check := p.inCheck()
	best, stand := -scoreInf, 0
	if !check {
		stand = p.evaluate()
		best = stand
		if best >= beta {
			return best
		}
		alpha = max(alpha, best)
	}
	ml := p.gen(e.bufs[ply][:0], !check)
	e.bufs[ply] = ml
	if len(ml) == 0 {
		if check {
			return -scoreMate + ply
		}
		return best // only noisy moves were generated; stalemate is left to search
	}
	sc := e.order(p, ml, NoMove, ply)
	for i := range ml {
		m := pick(ml, sc, i)
		if !check {
			if sc[i] < orderCapture {
				break // losing captures and useless promotions
			}
			gain := int(partInfo[p.sq[m.To()].Parts()&511].val)
			if m.Promotion() == Queen {
				gain += 850
			}
			if stand+gain+200 <= alpha {
				continue
			}
		}
		q := *p
		q.make(m)
		v := -e.quiesce(&q, -beta, -alpha, ply+1)
		if e.stop {
			return 0
		}
		if v > best {
			best = v
			if v > alpha {
				alpha = v
				e.pv[ply][0] = m
				n := copy(e.pv[ply][1:], e.pv[ply+1][:e.pvLen[ply+1]])
				e.pvLen[ply] = n + 1
				if alpha >= beta {
					break
				}
			}
		}
	}
	return best
}

const (
	orderHash    = 1 << 30
	orderCapture = 1 << 24
	orderKiller  = 1 << 21
)

func (e *Engine) order(p *position, ml []Move, hash Move, ply int) []int32 {
	sc := e.scores[ply]
	if cap(sc) < len(ml) {
		sc = make([]int32, len(ml)+64)
		e.scores[ply] = sc
	}
	sc = sc[:len(ml)]
	us := p.turn
	for i, m := range ml {
		dst := p.sq[m.To()]
		capture := dst != 0 && dst.Color() != us || m.IsEnPassant()
		switch {
		case m == hash:
			sc[i] = orderHash
		case capture || m.Promotion() == Queen:
			victim := partInfo[dst.Parts()&511].val
			if dst != 0 && dst.Color() == us {
				victim = 0
			}
			if m.IsEnPassant() {
				victim = 100
			}
			if m.Promotion() == Queen {
				victim += 850
			}
			mover := partInfo[m.Moving()].val
			sc[i] = orderCapture + int32(victim)*16 - int32(mover)/8
			if capture && m.Promotion() == NoPart && mover > victim && p.losing(m, int(victim)) {
				sc[i] = -orderCapture + int32(victim)*16 - int32(mover)
			}
		case m == e.killers[ply][0]:
			sc[i] = orderKiller + 1
		case m == e.killers[ply][1]:
			sc[i] = orderKiller
		default:
			sc[i] = e.history[us][m.From()][m.To()]
			if p.fusion && m.Promotion() == Pawn {
				sc[i] -= 1 << 18
			}
		}
	}
	return sc
}

// losing reports whether a capture loses material by static exchange. Fused
// stacks count at their full value, since they are taken as a unit.
func (p *position) losing(m Move, victim int) bool {
	to := int(m.To())
	occ := p.occ()
	if !m.IsSplit() {
		occ &^= 1 << m.From()
	}
	var gain [32]int
	gain[0] = victim
	onSq := int(partInfo[m.Moving()].val)
	side := p.turn ^ 1
	d := 0
	for d < 30 {
		att := p.attackersTo(to, occ|1<<to, side) & occ &^ (1 << to)
		if att == 0 {
			break
		}
		from, low := 0, 1<<30
		for ; att != 0; att &= att - 1 {
			s := bits.TrailingZeros64(att)
			v := int(partInfo[p.sq[s].Parts()&511].val)
			if p.sq[s].Parts() == Parts(King) {
				v = 20000
			}
			if v < low {
				from, low = s, v
			}
		}
		if low == 20000 && p.attackersTo(to, occ&^(1<<from), side^1)&occ&^(1<<to) != 0 {
			break // the king cannot recapture into an attack
		}
		d++
		gain[d] = onSq - gain[d-1]
		onSq = low
		occ &^= 1 << from
		side ^= 1
	}
	for ; d > 0; d-- {
		gain[d-1] = -max(-gain[d-1], gain[d])
	}
	return gain[0] < 0
}

func pick(ml []Move, sc []int32, i int) Move {
	b := i
	for j := i + 1; j < len(ml); j++ {
		if sc[j] > sc[b] {
			b = j
		}
	}
	ml[i], ml[b] = ml[b], ml[i]
	sc[i], sc[b] = sc[b], sc[i]
	return ml[i]
}

// ProveMate reports whether the side to move can force checkmate within n moves,
// checking every defence, with no heuristics. budget caps the positions visited
// (0 = 5 million); proved is false when the budget runs out first. The returned
// line is one longest defence.
func ProveMate(b *Board, n int, budget int) (line []Move, proved bool) {
	if budget <= 0 {
		budget = 5_000_000
	}
	for k := 1; k <= n; k++ {
		if l, ok := proveAttack(&b.pos, k, &budget); ok {
			return l, true
		}
		if budget <= 0 {
			break
		}
	}
	return nil, false
}

func proveAttack(p *position, n int, budget *int) ([]Move, bool) {
	ml := p.gen(nil, false)
	next := make([]position, len(ml))
	checks := make([]bool, len(ml))
	for i, m := range ml {
		next[i] = *p
		next[i].make(m)
		checks[i] = next[i].inCheck()
	}
	for pass := 0; pass < 2; pass++ { // checks first, then quiet moves
		if pass == 1 && n == 1 {
			break // a quiet move cannot be mate
		}
		for i, m := range ml {
			if checks[i] != (pass == 0) {
				continue
			}
			if *budget--; *budget <= 0 {
				return nil, false
			}
			if l, ok := proveDefence(&next[i], n, budget); ok {
				return append([]Move{m}, l...), true
			}
		}
	}
	return nil, false
}

func proveDefence(p *position, n int, budget *int) ([]Move, bool) {
	ml := p.gen(nil, false)
	if len(ml) == 0 {
		return nil, p.inCheck()
	}
	if n <= 1 || p.half >= 100 {
		return nil, false
	}
	var longest []Move
	for _, m := range ml {
		q := *p
		q.make(m)
		var l []Move
		ok := false
		for k := 1; k < n && !ok; k++ {
			l, ok = proveAttack(&q, k, budget)
		}
		if !ok {
			return nil, false
		}
		if len(l)+1 > len(longest) {
			longest = append([]Move{m}, l...)
		}
	}
	return longest, true
}

// ProveMate confirms a forced mate within n moves by letting the engine choose
// the attacker's moves and checking every defence exhaustively. A true result is
// certain; false only means no proof was found. It reaches far deeper than the
// package-level ProveMate, which also searches every attacking move.
func (e *Engine) ProveMate(b *Board, n int) (line []Move, proved bool) {
	return e.proveAttack(&b.pos, n)
}

func (e *Engine) proveAttack(p *position, n int) ([]Move, bool) {
	if n <= 0 {
		return nil, false
	}
	b := Board{pos: *p}
	l := e.Search(context.Background(), &b, Limits{Nodes: 200_000, Depth: 2*n + 2})
	if len(l) == 0 || l[0].Score.Mate <= 0 || l[0].Score.Mate > n {
		return nil, false
	}
	m := l[0].Moves[0]
	b.pos.make(m)
	replies := b.LegalMoves()
	if len(replies) == 0 {
		return []Move{m}, b.pos.inCheck()
	}
	if b.pos.half >= 100 {
		return nil, false
	}
	var longest []Move
	for _, r := range replies {
		q := b.pos
		q.make(r)
		rest, ok := e.proveAttack(&q, n-1)
		if !ok {
			return nil, false
		}
		if len(rest)+1 > len(longest) {
			longest = append([]Move{r}, rest...)
		}
	}
	return append([]Move{m}, longest...), true
}
