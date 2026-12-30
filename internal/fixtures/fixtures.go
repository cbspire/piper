// Package fixtures holds pairs of small pages that differ in one known way,
// for the tests of the other packages.
package fixtures

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
)

//go:embed pages
var files embed.FS

// Case is a pair of pages. Reference and Target are paths to append to the
// base URL of Serve.
type Case struct {
	Name      string
	Reference string
	Target    string
	Expect    Expect
}

// Expect says how the target differs from the reference.
type Expect struct {
	Description string `json:"description"`
	Same        bool   `json:"same"`       // both render the same pixels
	MobileOnly  bool   `json:"mobileOnly"` // the same on a desktop viewport

	Selector  string `json:"selector"` // the element responsible for the difference
	Property  string `json:"property"` // a computed longhand that differs on it
	Reference string `json:"reference"`
	Target    string `json:"target"`
	Category  string `json:"category"` // of model.Category
	Variable  string `json:"variable"` // custom property the value comes from
	Repeated  int    `json:"repeated"` // elements that share the cause
	Moved     int    `json:"moved"`    // elements displaced by the cause
	Unstable  string `json:"unstable"` // element that keeps changing by itself

	Title      string `json:"title"`      // words that the title of its finding has
	First      bool   `json:"first"`      // its finding comes before all the others
	Findings   int    `json:"findings"`   // findings in the report, no more and no less
	MinImpact  int    `json:"minImpact"`  // changed pixels that the cause has to account for
	Suppressed string `json:"suppressed"` // element whose difference is left out
	Writes     string `json:"writes"`     // value that the proposed fix has to use
	Never      string `json:"never"`      // property that no finding may propose

	Fix string `json:"fix"` // CSS that makes the target identical; empty when CSS cannot
}

// Cases returns all the pairs, sorted by name.
func Cases() []Case {
	entries, err := files.ReadDir("pages")
	if err != nil {
		panic(err)
	}
	var out []Case
	for _, e := range entries {
		c := Case{Name: e.Name(), Reference: "/" + e.Name() + "/reference.html", Target: "/" + e.Name() + "/target.html"}
		raw, err := files.ReadFile("pages/" + e.Name() + "/expect.json")
		if err == nil {
			err = json.Unmarshal(raw, &c.Expect)
		}
		if err != nil {
			panic(fmt.Sprintf("fixture %s: %v", e.Name(), err))
		}
		out = append(out, c)
	}
	return out
}

// Get returns the case with a name. It panics when there is none.
func Get(name string) Case {
	for _, c := range Cases() {
		if c.Name == name {
			return c
		}
	}
	panic("no fixture " + name)
}

// Serve starts a server for the pages on a loopback address, which a browser
// has to be allowed to reach.
func Serve() (baseURL string, close func()) {
	root, err := fs.Sub(files, "pages")
	if err != nil {
		panic(err)
	}
	s := httptest.NewServer(http.FileServerFS(root))
	return s.URL, func() { s.CloseClientConnections(); s.Close() }
}
