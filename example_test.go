package fusor_test

import (
	"fmt"
	"strings"

	"github.com/dr-farooq/fusor"
)

func Example() {
	board := fusor.NewBoard()
	for _, san := range strings.Fields("e4 e5 Qh5 Nc6 Bc4 Nf6 Qxf7#") {
		if _, err := board.PushSAN(san); err != nil {
			fmt.Println(err)
			return
		}
	}
	fmt.Println(board.IsCheckmate(), board.Result())
	fmt.Println(board.FEN())
	// Output:
	// true 1-0
	// r1bqkb1r/pppp1Qpp/2n2n2/4p3/2B1P3/8/PPPP1PPP/RNB1K1NR b KQkq - 0 4
}

func ExampleNewFusionBoard() {
	board := fusor.NewFusionBoard()
	board.PushSAN("N&d2")
	board.PushSAN("e5")
	board.PushSAN("NPd2d4")
	fmt.Println(board.BoardFEN())
	// Output: rnbqkbnr/pppp1ppp/8/4p3/3(NP)4/8/PPP1PPPP/R1BQKBNR
}

func ExampleEngine_BestMove() {
	board, _ := fusor.ParseFEN("6k1/5ppp/8/8/8/8/5PPP/3R2K1 w - - 0 1")
	engine := fusor.NewEngine(16)
	fmt.Println(board.SAN(engine.BestMove(board, fusor.Limits{Depth: 4})))
	// Output: Rd8#
}
