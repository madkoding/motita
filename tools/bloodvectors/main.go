// Command bloodvectors writes the parity vectors of the migration to Blood: what each Go package
// answers for a fixed set of inputs, as JSON under blood/testdata. The Blood ports are tested
// against the same files, so a port that drifts from Go fails there, and a change in Go that the
// vectors do not have yet fails in this tool's test.
//
//	go run ./tools/bloodvectors
//
// It is run from the root of the repository.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
)

// Case is one call and what Go answered. The shape is the same for every module so that one
// reader serves them all: strings in S, lists of strings in L, a number in N.
type Case struct {
	Fn   string     `json:"call"`
	S    []string   `json:"s"`
	L    [][]string `json:"l"`
	N    int        `json:"n"`
	Want []string   `json:"want"`
}

// render is a module's file: one case per line, so a change reads well in a diff.
func render(cases []Case) []byte {
	out := []byte("[\n")
	for i, c := range cases {
		c.S, c.Want = orEmpty(c.S), orEmpty(c.Want)
		if c.L == nil {
			c.L = [][]string{}
		}
		for j := range c.L {
			c.L[j] = orEmpty(c.L[j])
		}
		line, _ := json.Marshal(c) // strings and numbers always marshal
		out = append(out, line...)
		if i < len(cases)-1 {
			out = append(out, ',')
		}
		out = append(out, '\n')
	}
	return append(out, "]\n"...)
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return slices.Clone(s)
}

// files is every module's file name and content.
func files() map[string][]byte {
	out := map[string][]byte{}
	for name, cases := range modules() {
		out[name+".json"] = render(cases)
	}
	return out
}

// dir is where the vectors live, from the root of the repository.
const dir = "blood/testdata"

func run(errOut io.Writer) int {
	for name, body := range files() {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o600); err != nil {
			fmt.Fprintln(errOut, err)
			return 1
		}
	}
	return 0
}

// exit is a variable so a test can run main.
var exit = os.Exit

func main() { exit(run(os.Stderr)) }
