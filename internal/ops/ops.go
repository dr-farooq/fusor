// Package ops implements the operations shared by the CLI and the MCP server.
package ops

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/dr-farooq/fusor"
	"github.com/dr-farooq/fusor/games"
)

// Site is where results link to.
const Site = "https://www.fusorchess.com"

// Position identifies a position in a request.
type Position struct {
	FEN     string `json:"fen,omitempty"`
	Moves   string `json:"moves,omitempty"`
	Variant string `json:"variant,omitempty"`
}

// Board builds the board, replaying Moves (SAN or UCI, numbers allowed) from FEN.
func (p Position) Board() (*fusor.Board, error) {
	v, err := fusor.ParseVariant(p.Variant)
	if err != nil {
		return nil, err
	}
	fen := strings.TrimSpace(p.FEN)
	if fen == "" || fen == "startpos" {
		fen = fusor.StartingFEN
	}
	if p.Variant == "" && strings.Contains(fen, "(") {
		v = fusor.Fusion
	}
	b, err := fusor.ParseFENVariant(fen, v)
	if err != nil {
		return nil, err
	}
	for i, w := range strings.FieldsFunc(p.Moves, func(r rune) bool { return r == ' ' || r == ',' || r == '\n' || r == '\t' }) {
		if t := strings.TrimLeft(w, "0123456789"); t == "" {
			continue
		} else if t[0] == '.' {
			if w = strings.TrimLeft(t, "."); w == "" {
				continue
			}
		}
		if _, err := b.PushMove(w); err != nil {
			return nil, fmt.Errorf("move %d (%s): %w", i+1, w, err)
		}
	}
	return b, nil
}

// MoveInfo is one legal move.
type MoveInfo struct {
	UCI     string `json:"uci"`
	SAN     string `json:"san"`
	Capture bool   `json:"capture,omitempty"`
	Check   bool   `json:"check,omitempty"`
	Fuse    bool   `json:"fuse,omitempty"`
	Split   bool   `json:"split,omitempty"`
}

// State is the outcome part of every position reply.
type State struct {
	FEN      string `json:"fen"`
	Variant  string `json:"variant"`
	Turn     string `json:"turn"`
	Check    bool   `json:"check"`
	GameOver bool   `json:"game_over"`
	Result   string `json:"result"`
	Reason   string `json:"reason,omitempty"`
}

func state(b *fusor.Board) State {
	s := State{FEN: b.FEN(), Variant: b.Variant().String(), Turn: b.Turn().String(), Check: b.IsCheck(), Result: b.Result()}
	if o, over := b.Outcome(); over {
		s.GameOver, s.Reason = true, string(o.Termination)
	}
	return s
}

func (s State) line() string {
	if s.GameOver {
		return "Game over: " + s.Result + " by " + s.Reason
	}
	t := s.Turn + " to move"
	if s.Check {
		t += ", in check"
	}
	return t
}

// LegalReply lists legal moves.
type LegalReply struct {
	State
	Count int        `json:"count"`
	Moves []MoveInfo `json:"moves"`
}

// Legal lists the legal moves, optionally only those from one square.
func Legal(p Position, from string) (*LegalReply, error) {
	b, err := p.Board()
	if err != nil {
		return nil, err
	}
	only := fusor.NoSquare
	if from != "" {
		var ok bool
		if only, ok = fusor.ParseSquare(from); !ok {
			return nil, fmt.Errorf("bad square %q", from)
		}
	}
	r := &LegalReply{State: state(b), Moves: []MoveInfo{}}
	for _, m := range b.LegalMoves() {
		if only != fusor.NoSquare && m.From() != only {
			continue
		}
		r.Moves = append(r.Moves, MoveInfo{m.UCI(), b.SAN(m), b.IsCapture(m), b.GivesCheck(m), b.IsFuse(m), m.IsSplit()})
	}
	sort.Slice(r.Moves, func(i, j int) bool { return r.Moves[i].SAN < r.Moves[j].SAN })
	r.Count = len(r.Moves)
	return r, nil
}

func (r *LegalReply) Text() string {
	var sans []string
	for _, m := range r.Moves {
		sans = append(sans, m.SAN)
	}
	return fmt.Sprintf("%s\n%s\n%d legal moves: %s", r.FEN, r.line(), r.Count, strings.Join(sans, " "))
}

// PlayReply is the position after playing moves.
type PlayReply struct {
	State
	Line  string `json:"line"`
	Board string `json:"board"`
}

// Play validates and plays the moves in p.
func Play(p Position) (*PlayReply, error) {
	b, err := p.Board()
	if err != nil {
		return nil, err
	}
	g := fusor.NewGame(b)
	return &PlayReply{state(b), g.Board().VariationSAN(g.Moves), b.String()}, nil
}

func (r *PlayReply) Text() string {
	return strings.TrimLeft(r.Line+"\n\n", "\n") + r.Board + "\n\n" + r.FEN + "\n" + r.line()
}

// Search bounds an engine search.
type Search struct {
	Depth  int    `json:"depth,omitempty"`
	Nodes  uint64 `json:"nodes,omitempty"`
	Millis int    `json:"movetime_ms,omitempty"`
	Lines  int    `json:"lines,omitempty"`
}

// LineInfo is one engine line. Scores are from the side to move.
type LineInfo struct {
	Move  string      `json:"move"`
	UCI   string      `json:"uci"`
	Score fusor.Score `json:"score"`
	Win   float64     `json:"win_percent"`
	Line  string      `json:"line"`
	Depth int         `json:"depth"`
}

func search(ctx context.Context, b *fusor.Board, s Search) []LineInfo {
	l := fusor.Limits{Depth: s.Depth, Nodes: s.Nodes, Time: time.Duration(s.Millis) * time.Millisecond, MultiPV: s.Lines}
	if l.Depth == 0 && l.Nodes == 0 && l.Time == 0 {
		l.Nodes = 1_000_000
	}
	out := []LineInfo{}
	for _, x := range fusor.NewEngine(64).Search(ctx, b, l) {
		out = append(out, LineInfo{b.SAN(x.Moves[0]), x.Moves[0].UCI(), x.Score, round1(x.Score.WinPercent()), b.VariationSAN(x.Moves), x.Depth})
	}
	return out
}

func round1(f float64) float64 { return float64(int(f*10+0.5)) / 10 }

// BestReply is the engine's answer.
type BestReply struct {
	State
	Lines []LineInfo `json:"lines"`
}

// Best searches for the best move.
func Best(ctx context.Context, p Position, s Search) (*BestReply, error) {
	b, err := p.Board()
	if err != nil {
		return nil, err
	}
	r := &BestReply{State: state(b), Lines: []LineInfo{}}
	if !r.GameOver {
		r.Lines = search(ctx, b, s)
	}
	return r, nil
}

func (r *BestReply) Text() string {
	if r.GameOver {
		return r.line()
	}
	return r.line() + "\n" + linesText(r.Lines)
}

func linesText(ls []LineInfo) string {
	var sb strings.Builder
	for i, l := range ls {
		if i > 0 {
			sb.WriteByte('\n')
		}
		fmt.Fprintf(&sb, "%s  %s  (depth %d)  %s", l.Move, l.Score, l.Depth, l.Line)
	}
	return sb.String()
}

// ExplainReply answers most questions about a position at once.
type ExplainReply struct {
	State
	Board       string     `json:"board"`
	Material    string     `json:"material"`
	LegalMoves  int        `json:"legal_moves"`
	Checks      []string   `json:"checks"`
	Captures    []string   `json:"captures"`
	Fusions     []string   `json:"fusions,omitempty"`
	CheckedBy   []string   `json:"checked_by,omitempty"`
	Undefended  []string   `json:"attacked_and_undefended"`
	FusedPieces []string   `json:"fused_pieces,omitempty"`
	Best        []LineInfo `json:"best"`
	Summary     string     `json:"summary"`
}

// Explain reports status, material, checks, captures, loose pieces and best lines.
func Explain(ctx context.Context, p Position, s Search) (*ExplainReply, error) {
	b, err := p.Board()
	if err != nil {
		return nil, err
	}
	r := &ExplainReply{State: state(b), Board: b.String(), Checks: []string{}, Captures: []string{}, Undefended: []string{}, Best: []LineInfo{}}
	for _, m := range b.LegalMoves() {
		r.LegalMoves++
		san := b.SAN(m)
		if b.GivesCheck(m) {
			r.Checks = append(r.Checks, san)
		}
		if b.IsCapture(m) {
			r.Captures = append(r.Captures, san)
		}
		if b.IsFuse(m) {
			r.Fusions = append(r.Fusions, san)
		}
	}
	var count [2][7]int
	for sq := fusor.Square(0); sq < 64; sq++ {
		pc := b.PieceAt(sq)
		if pc == 0 {
			continue
		}
		for _, x := range pc.Parts().List() {
			count[pc.Color()][x]++
		}
		if pc.IsFused() {
			r.FusedPieces = append(r.FusedPieces, pc.Symbol()+sq.String())
		}
		if !pc.Parts().Has(fusor.King) && b.IsAttackedBy(pc.Color().Other(), sq) && !b.IsAttackedBy(pc.Color(), sq) {
			r.Undefended = append(r.Undefended, pc.Color().String()+" "+pc.Parts().String()+sq.String())
		}
	}
	if b.IsCheck() {
		for _, sq := range b.Attackers(b.Turn().Other(), b.King(b.Turn())) {
			r.CheckedBy = append(r.CheckedBy, b.PieceAt(sq).Parts().String()+sq.String())
		}
	}
	r.Material = material(count)
	if s.Lines == 0 {
		s.Lines = 3
	}
	if !r.GameOver {
		r.Best = search(ctx, b, s)
	}
	r.Summary = summary(r)
	return r, nil
}

func material(c [2][7]int) string {
	val := [7]int{0, 0, 9, 5, 3, 3, 1}
	diff := 0
	var up, down []string
	for x := fusor.Queen; x <= fusor.Pawn; x++ {
		d := c[0][x] - c[1][x]
		diff += d * val[x]
		if d > 0 {
			up = append(up, fmt.Sprintf("%d%s", d, x))
		} else if d < 0 {
			down = append(down, fmt.Sprintf("%d%s", -d, x))
		}
	}
	if len(up)+len(down) == 0 {
		return "equal"
	}
	side := "level in points"
	if diff > 0 {
		side = fmt.Sprintf("white +%d", diff)
	} else if diff < 0 {
		side = fmt.Sprintf("black +%d", -diff)
	}
	return fmt.Sprintf("%s (white extra: %s; black extra: %s)", side, orNone(up), orNone(down))
}

func orNone(s []string) string {
	if len(s) == 0 {
		return "none"
	}
	return strings.Join(s, " ")
}

func summary(r *ExplainReply) string {
	if r.GameOver {
		return r.line() + "."
	}
	l := r.Best[0]
	who := strings.ToUpper(r.Turn[:1]) + r.Turn[1:]
	switch {
	case l.Score.Mate > 0:
		return fmt.Sprintf("%s mates in %d with %s.", who, l.Score.Mate, l.Move)
	case l.Score.Mate < 0:
		return fmt.Sprintf("%s is being mated in %d; %s holds out longest.", who, -l.Score.Mate, l.Move)
	}
	verdict := "The position is about equal"
	for _, t := range []struct {
		cp int
		s  string
	}{{500, "winning"}, {200, "much better"}, {70, "a little better"}} {
		if l.Score.CP >= t.cp {
			verdict = who + " is " + t.s
			break
		}
		if l.Score.CP <= -t.cp {
			verdict = who + " is " + strings.NewReplacer("winning", "losing", "better", "worse").Replace(t.s)
			break
		}
	}
	return fmt.Sprintf("%s (%s). Best is %s.", verdict, l.Score, l.Move)
}

func (r *ExplainReply) Text() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s\n\n%s\n%s\n%s\n\n", r.Board, r.FEN, r.line(), r.Summary)
	row := func(k string, v []string) {
		if len(v) > 0 {
			fmt.Fprintf(&sb, "%-12s%s\n", k, strings.Join(v, " "))
		}
	}
	fmt.Fprintf(&sb, "%-12s%s\n%-12s%d\n", "material", r.Material, "legal moves", r.LegalMoves)
	row("checked by", r.CheckedBy)
	row("fused", r.FusedPieces)
	row("checks", r.Checks)
	row("captures", r.Captures)
	if len(r.Undefended) > 0 {
		fmt.Fprintf(&sb, "%-12s%s\n", "loose", strings.Join(r.Undefended, ", "))
	}
	if len(r.Best) > 0 {
		sb.WriteString("\n" + linesText(r.Best))
	}
	return strings.TrimRight(sb.String(), "\n")
}

// SimText formats a simulation for people.
func SimText(r *fusor.SimResult) string {
	var sb strings.Builder
	n := float64(r.Games)
	fmt.Fprintf(&sb, "%d %s games, seed %d, %.1fs\n", r.Games, r.Variant, r.Seed, r.Seconds)
	fmt.Fprintf(&sb, "white %.1f%%  draw %.1f%%  black %.1f%%\n", float64(r.WhiteWins)/n*100, float64(r.Draws)/n*100, float64(r.BlackWins)/n*100)
	fmt.Fprintf(&sb, "white scores %.1f%% +-%.1f (95%%)\nmean length %.0f plies", r.WhiteScore*100, r.Margin*100, r.MeanPlies)
	if r.Variant == "fusion" {
		fmt.Fprintf(&sb, "\nfuses per game %.1f, splits %.1f", r.Fuses, r.Splits)
	}
	keys := make([]string, 0, len(r.Endings))
	for k := range r.Endings {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := r.Endings[keys[i]], r.Endings[keys[j]]
		return a > b || a == b && keys[i] < keys[j]
	})
	for _, k := range keys {
		fmt.Fprintf(&sb, "\n  %-24s%d", k, r.Endings[k])
	}
	if len(r.Fused) > 0 {
		sb.WriteString("\nfused piece   sides   owner's score")
		for _, f := range r.Fused[:min(12, len(r.Fused))] {
			fmt.Fprintf(&sb, "\n  %-12s%-8d%.1f%%", f.Parts, f.Games, f.Score*100)
		}
	}
	return sb.String()
}

// AnalysisReply is a graded game.
type AnalysisReply struct {
	White  string `json:"white"`
	Black  string `json:"black"`
	Result string `json:"result"`
	URL    string `json:"url,omitempty"`
	*fusor.GameReport
}

// Analyze grades a game given as PGN, or as the slug or search text of a
// library game.
func Analyze(ctx context.Context, pgn, game string, nodes uint64) (*AnalysisReply, error) {
	var g *fusor.Game
	var url string
	if game != "" {
		found, err := games.Find(game)
		if err != nil {
			return nil, err
		}
		if len(found) == 0 {
			return nil, fmt.Errorf("no library game matches %q", game)
		}
		if len(found) > 1 {
			var s []string
			for _, f := range found[:min(8, len(found))] {
				s = append(s, f.Slug)
			}
			return nil, fmt.Errorf("%q matches %d games, for example: %s", game, len(found), strings.Join(s, ", "))
		}
		g, url = found[0].Game, Site+"/engine/games/"+found[0].Slug
	} else {
		var err error
		if g, err = fusor.ReadGame(pgn); err != nil {
			return nil, err
		}
	}
	if len(g.Moves) == 0 {
		return nil, errors.New("the game has no moves")
	}
	rep, err := fusor.AnalyzeGame(ctx, g, fusor.AnalyzeOptions{Nodes: nodes})
	if err != nil {
		return nil, err
	}
	return &AnalysisReply{g.Tag("White"), g.Tag("Black"), g.Tag("Result"), url, rep}, nil
}

func (r *AnalysisReply) Text() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s - %s  %s\n", orQ(r.White), orQ(r.Black), r.Result)
	n := 0
	for i, m := range r.Moves {
		if m.Judgment == fusor.Good {
			continue
		}
		n++
		dots := "."
		if m.Color == "black" {
			dots = "..."
		}
		note := ""
		if i == r.TurningPoint {
			note = "  <- turning point"
		} else {
			for _, w := range r.MissedWins {
				if w == i {
					note = "  <- missed win"
				}
			}
		}
		fmt.Fprintf(&sb, "\n%d%s %s  %s (%.0f%% -> %.0f%%)%s\n    better: %s", m.Number, dots, m.Played, m.Judgment, m.WinBest, m.WinAfter, note, m.BestLine)
	}
	if n == 0 {
		sb.WriteString("\nNo inaccuracies found at this search depth.")
	}
	if r.URL != "" {
		sb.WriteString("\n\n" + r.URL)
	}
	return sb.String()
}

func orQ(s string) string {
	if s == "" {
		return "?"
	}
	return s
}

// GamesReply lists library games.
type GamesReply struct {
	Count int          `json:"count"`
	Games []games.Info `json:"games"`
	PGN   string       `json:"pgn,omitempty"` // when exactly one matches
}

// Games searches the library.
func Games(query string) (*GamesReply, error) {
	g, err := games.Find(query)
	if err != nil {
		return nil, err
	}
	r := &GamesReply{Count: len(g), Games: g}
	if g == nil {
		r.Games = []games.Info{}
	}
	if len(g) == 1 {
		r.PGN = g[0].Game.String()
	}
	return r, nil
}

func (r *GamesReply) Text() string {
	if r.PGN != "" {
		return strings.TrimRight(r.PGN, "\n")
	}
	var sb strings.Builder
	for _, g := range r.Games {
		fmt.Fprintf(&sb, "%s  %-9s%s - %s", g.Year, g.Result, g.White, g.Black)
		if g.Name != "" {
			fmt.Fprintf(&sb, " (%s)", g.Name)
		}
		fmt.Fprintf(&sb, "  [%s]\n", g.Slug)
	}
	fmt.Fprintf(&sb, "%d games", r.Count)
	return sb.String()
}
