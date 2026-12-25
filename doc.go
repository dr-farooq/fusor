// Package fusor is a fast chess library for ordinary chess and for fusion chess,
// the variant played at https://www.fusorchess.com, where friendly pieces merge,
// move as either part, and split apart again.
//
// The API mirrors python-chess in Go naming, so code reads the way you expect:
//
//	board := fusor.NewBoard()
//	board.PushSAN("e4")
//	board.LegalMoves()
//	board.IsCheckmate()
//	board.FEN()
//
// It has no dependencies. Beyond the rules it includes a search engine (Engine),
// a parallel game simulator (Simulate), whole-game analysis (AnalyzeGame) and an
// exhaustive mate prover (ProveMate). All of them work in both variants.
package fusor
