package report

import (
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"html/template"
	"io"

	"github.com/cbspire/piper/internal/model"
)

var (
	//go:embed assets/report.html
	pageHTML string
	//go:embed assets/report.css
	pageCSS string
	//go:embed assets/report.js
	pageJS string

	page = template.Must(template.New("report").Parse(pageHTML))

	// Only these two inline blocks can run or style anything, and nothing can
	// be loaded: a string that escaped its context would still be inert.
	pageCSP = "default-src 'none'; img-src data:; style-src '" + hash(pageCSS) + "'; script-src '" + hash(pageJS) +
		"'; base-uri 'none'; form-action 'none'"
)

func hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return "sha256-" + base64.StdEncoding.EncodeToString(h[:])
}

// HTML writes one self-contained interactive file. images holds PNG files by
// artifact name; missing ones disable the views that need them.
func HTML(w io.Writer, r *model.Report, images map[string][]byte) error {
	type img struct {
		Name string
		Src  template.URL
	}
	var list []img
	for _, name := range []string{model.ArtifactReference, model.ArtifactTarget, model.ArtifactDiff, model.ArtifactHeatmap} {
		if b := images[name]; len(b) > 0 {
			// Base64 of our own PNG file: nothing in it needs escaping.
			list = append(list, img{name, template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(b))})
		}
	}
	return page.Execute(w, map[string]any{
		"CSP": pageCSP, "CSS": template.CSS(pageCSS), "JS": template.JS(pageJS),
		"Title": Clean(r.Target.Title), "Report": r, "Images": list,
	})
}
