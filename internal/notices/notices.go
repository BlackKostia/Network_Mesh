// Package notices names the works of others that are in the program, with their
// licenses. Most of these ask for that wherever the program goes.
package notices

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"runtime"
	"slices"
	"strings"
	"sync"
)

//go:generate go run ./gen

//go:embed notices.json
var file []byte

// Trademark is a line that the owner of the name WireGuard asks for.
const Trademark = `"WireGuard" is a registered trademark of Jason A. Donenfeld.`

// A Part is a work of others.
type Part struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	License string `json:"license"`
	// On are the systems whose program has it: values of GOOS.
	On []string `json:"on"`
	// Texts are places in List.Texts.
	Texts []int `json:"texts"`
}

type List struct {
	Parts []Part   `json:"parts"`
	Texts []string `json:"texts"`
}

var all = sync.OnceValues(func() (l List, err error) {
	err = json.Unmarshal(file, &l)
	return l, err
})

// Here returns what is in the program for this system.
func Here() (List, error) {
	l, err := all()
	return l.On(runtime.GOOS), err
}

// On returns what is in the program for one system.
func (l List) On(system string) List {
	out := List{Parts: []Part{}}
	place := map[int]int{}
	for _, p := range l.Parts {
		if !slices.Contains(p.On, system) {
			continue
		}
		p.Texts = slices.Clone(p.Texts)
		for i, t := range p.Texts {
			if _, ok := place[t]; !ok {
				place[t] = len(out.Texts)
				out.Texts = append(out.Texts, l.Texts[t])
			}
			p.Texts[i] = place[t]
		}
		out.Parts = append(out.Parts, p)
	}
	return out
}

// Print writes the whole list as text.
func Print(w io.Writer) error {
	l, err := Here()
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "Network_Mesh contains works of others. %s\nOther names belong to their owners too.\n", Trademark)
	for i, text := range l.Texts {
		fmt.Fprintf(w, "\n%s\n\n", strings.Repeat("=", 72))
		for _, p := range l.Parts {
			if slices.Contains(p.Texts, i) {
				fmt.Fprintf(w, "%s (%s)\n", strings.TrimSpace(p.Name+" "+p.Version), p.License)
			}
		}
		fmt.Fprintf(w, "\n%s\n", text)
	}
	return nil
}
