package remediate

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/cbspire/piper/internal/capture"
	"github.com/cbspire/piper/internal/engine"
	"github.com/cbspire/piper/internal/model"
)

// TestSite repairs a small site in Chromium. Its pages share a stylesheet: the
// container is too narrow, which moves everything inside; the badge has the
// wrong colour only on the first page; the menu is wrong only on mobile.
func TestSite(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a browser")
	}
	if _, err := capture.FindChromium(""); err != nil {
		t.Skip(err)
	}
	ref := httptest.NewServer(http.FileServer(http.Dir("testdata/reference")))
	defer ref.Close()
	tgt := httptest.NewServer(http.FileServer(http.Dir("testdata/target")))
	defer tgt.Close()
	o := model.DefaultOptions()
	o.AllowInternal = []string{strings.TrimPrefix(ref.URL, "http://"), strings.TrimPrefix(tgt.URL, "http://")}
	run := With(engine.New(engine.Config{}), "test")
	q := Request{Reference: ref.URL + "/", Target: tgt.URL + "/", ValidatePages: []string{"/about.html"},
		Viewports: []model.Viewport{model.Desktop, model.Mobile}, Options: o}

	var logs [2][]byte
	var log *Log
	for i := range logs {
		var err error
		if log, err = run(t.Context(), q); err != nil {
			t.Fatal(err)
		}
		c := *log
		c.CreatedAt = c.CreatedAt.Truncate(1 << 62)
		logs[i], _ = json.Marshal(&c)
	}
	if !bytes.Equal(logs[0], logs[1]) {
		t.Errorf("two runs differ:\n%s\n%s", logs[0], logs[1])
	}
	var b bytes.Buffer
	log.Markdown(&b)
	if os.Getenv("PIPER_TEST_VERBOSE") != "" {
		t.Log(b.String())
	}
	if !log.Improved || !log.Valid {
		t.Fatal(b.String())
	}
	var resolved int
	var broke, media bool
	for _, it := range log.Iterations {
		if it.Accepted {
			resolved = max(resolved, it.Pages[0].Before.Areas-it.Pages[0].After.Areas)
			media = media || it.Media != ""
		}
		for _, p := range it.Pages {
			broke = broke || !it.Accepted && p.Validate && p.Worse != ""
		}
	}
	for _, k := range log.Skipped { // read in the document of that page, before a trial
		broke = broke || k.Class == ClassConflict && strings.Contains(k.Page, "/about.html")
	}
	if !broke {
		t.Error("no fix was refused because of the other page")
	}
	if !media {
		t.Error("no fix was kept for mobile only")
	}
	seen := map[string]bool{}
	for _, it := range log.Iterations {
		if seen[it.CSS] {
			t.Errorf("tried twice, with the same patches: %s", it.CSS)
		}
		seen[it.CSS] = true
		if it.Accepted {
			clear(seen) // what was refused gets another chance
		}
	}
	if resolved < 2 {
		t.Error("the outer cause did not resolve the inner differences")
	}
	for _, p := range log.Pages {
		if p.Worse != "" || p.After.Changed > p.Before.Changed {
			t.Errorf("%s got worse: %s", p.label(), p.Worse)
		}
	}
	if t.Failed() {
		t.Log(b.String())
	}
}
