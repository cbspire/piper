package fixtures

import (
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

func TestCases(t *testing.T) {
	base, stop := Serve()
	defer stop()
	external := regexp.MustCompile(`(?i)(https?:)?//[a-z0-9]`)
	seen := map[string]bool{}
	for _, c := range Cases() {
		seen[c.Name] = true
		if c.Expect.Description == "" || !c.Expect.Same && (c.Expect.Selector == "" || c.Expect.Category == "") {
			t.Errorf("%s: incomplete expect.json", c.Name)
		}
		for _, path := range []string{c.Reference, c.Target} {
			body := get(t, base+path)
			for _, m := range regexp.MustCompile(`(?:href|src)="([a-z-]+\.(?:css|js))"`).FindAllStringSubmatch(body, -1) {
				body += get(t, base+path[:strings.LastIndex(path, "/")+1]+m[1])
			}
			if m := external.FindString(body); m != "" {
				t.Errorf("%s refers to another site: %s", path, m)
			}
		}
	}
	for _, name := range strings.Fields(`one-px-offset typography color spacing missing-element extra-element
		same-render-different-html ancestor-typography parent-shift vertical-shift dynamic repeated-components
		different-height responsive css-variables fix-verification identical
		ranking footer-layout missing-group shadow-elsewhere tiny flow-start map-tiles`) {
		if !seen[name] {
			t.Errorf("no case %s", name)
		}
	}
}

func get(t *testing.T, url string) string {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("%s: %s %v", url, res.Status, err)
	}
	return string(body)
}
