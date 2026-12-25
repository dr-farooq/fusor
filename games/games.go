// Package games embeds a library of famous chess games as PGN.
package games

import (
	_ "embed"
	"errors"
	"io"
	"strings"
	"sync"

	"github.com/dr-farooq/fusor"
)

//go:embed games.pgn
var pgn string

// Info describes one game in the library.
type Info struct {
	Slug   string `json:"slug"`
	Name   string `json:"name,omitempty"` // popular name, such as "The Opera Game"
	White  string `json:"white"`
	Black  string `json:"black"`
	Year   string `json:"year"`
	Event  string `json:"event"`
	Result string `json:"result"`

	Game *fusor.Game `json:"-"`
}

var load = sync.OnceValues(func() ([]Info, error) {
	var out []Info
	r := fusor.NewPGNReader(strings.NewReader(pgn))
	for {
		g, err := r.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		year, _, _ := strings.Cut(g.Tag("Date"), ".")
		out = append(out, Info{
			Slug: g.Tag("Slug"), Name: g.Tag("Nickname"), White: g.Tag("White"), Black: g.Tag("Black"),
			Year: year, Event: g.Tag("Event"), Result: g.Tag("Result"), Game: g,
		})
	}
})

// All returns every game, oldest first.
func All() ([]Info, error) { return load() }

// Find returns games whose slug, players, name, year or event contain every word
// of query, ignoring case.
func Find(query string) ([]Info, error) {
	all, err := load()
	if err != nil {
		return nil, err
	}
	words := strings.Fields(strings.ToLower(query))
	var out []Info
next:
	for _, g := range all {
		if g.Slug == query {
			return []Info{g}, nil
		}
		text := strings.ToLower(strings.Join([]string{g.Slug, g.Name, g.White, g.Black, g.Year, g.Event}, " "))
		for _, w := range words {
			if !strings.Contains(text, w) {
				continue next
			}
		}
		out = append(out, g)
	}
	return out, nil
}
