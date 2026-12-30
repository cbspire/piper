package report

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/cbspire/piper/internal/model"
)

const hostile = "</script><script>alert(1)</script><img src=x onerror=alert(2)> [x](javascript:alert(3)) ``` @everyone \x1b[31mred\u202e {{.}} <!-- https://evil.example"

func hostileReport() *model.Report {
	ref := &model.ElementRef{Selector: hostile, HTML: hostile, Text: hostile, Tag: "p", Rect: model.Rect{X: 1, Y: 2, W: 30, H: 40}}
	return &model.Report{
		Schema: "1.0", ID: "abc", Options: model.DefaultOptions(),
		Reference: model.Side{URL: "https://reference.example/" + hostile, Title: hostile},
		Target:    model.Side{URL: "https://target.example/", Title: hostile},
		Summary:   model.Summary{Similarity: 0.99999, ChangedPixels: 1, Findings: 1, Matched: 4},
		Findings: []model.Finding{{
			ID: "f1", Title: hostile, Severity: model.SeverityHigh, Category: model.CategoryColor, Reference: ref, Target: ref, Regions: []string{"r1"},
			Styles: []model.StyleDiff{{Property: "color", Reference: hostile, Target: hostile}},
			Cause:  model.Cause{Status: model.CauseProbable, Summary: hostile, Evidence: []string{hostile}, Declaration: hostile, Rules: []model.Rule{{Selector: hostile, Value: hostile}}},
			Fix:    &model.Fix{CSS: ".a { content: '" + hostile + "' }", Verification: &model.Verification{Status: "resolved", BeforePixels: 5, Restored: true}},
		}},
		Regions:  []model.Region{{ID: "r1", Reference: &model.Rect{X: 1, Y: 1, W: 5, H: 5}, Target: &model.Rect{X: 1, Y: 1, W: 5, H: 5}}},
		Warnings: []string{hostile},
	}
}

func samplePNG() []byte {
	var b bytes.Buffer
	png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, 60, 80)))
	return b.Bytes()
}

func TestHTMLIsInert(t *testing.T) {
	img := samplePNG()
	var b bytes.Buffer
	if err := HTML(&b, hostileReport(), map[string][]byte{model.ArtifactReference: img, model.ArtifactTarget: img, model.ArtifactDiff: img, model.ArtifactHeatmap: img, "x\"><script>": img}); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	// Exactly our own script elements and images, whatever the strings say.
	if n := strings.Count(strings.ToLower(out), "<script"); n != 2 {
		t.Errorf("%d script elements", n)
	}
	if n := strings.Count(out, "</script>"); n != 2 {
		t.Errorf("%d script ends", n)
	}
	if n := strings.Count(out, "<img"); n != 4 {
		t.Errorf("%d images", n)
	}
	if strings.Contains(out, "<!--") {
		t.Error("a comment opened")
	}
	// The policy names the hash of what is really in the file.
	js := out[strings.LastIndex(out, "<script>")+len("<script>") : strings.LastIndex(out, "</script>")]
	css := out[strings.Index(out, "<style>")+len("<style>") : strings.Index(out, "</style>")]
	policy := strings.NewReplacer("&#43;", "+", "&#39;", "'").Replace(regexp.MustCompile(`Content-Security-Policy" content="([^"]+)"`).FindStringSubmatch(out)[1])
	for _, want := range []string{"default-src 'none'", "script-src '" + hash(js) + "'", "style-src '" + hash(css) + "'"} {
		if !strings.Contains(policy, want) {
			t.Errorf("no %s in %s", want, policy)
		}
	}
	if strings.Contains(policy, "unsafe") {
		t.Error("unsafe policy")
	}
	// The data survives the trip.
	data := out[strings.Index(out, `id="data">`)+len(`id="data">`):]
	data = data[:strings.Index(data, "</script>")]
	var back model.Report
	if err := json.Unmarshal([]byte(data), &back); err != nil {
		t.Fatal(err)
	}
	if back.Findings[0].Title != hostile {
		t.Errorf("title: %q", back.Findings[0].Title)
	}
	if regexp.MustCompile(`(src|href)="(https?:)?//`).MatchString(out) {
		t.Error("external resource")
	}
	if path := os.Getenv("PIPER_TEST_HTML"); path != "" { // to look at it
		os.WriteFile(path, b.Bytes(), 0o600)
	}
}

func TestScriptHasNoHTMLSinks(t *testing.T) {
	for _, s := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "new Function", "DOMParser"} {
		if strings.Contains(pageJS, s) {
			t.Errorf("%s in the script", s)
		}
	}
}

func TestMarkdown(t *testing.T) {
	var b bytes.Buffer
	if err := Markdown(&b, hostileReport()); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	// What is left once code spans and blocks are gone is what renders.
	rendered := strings.ReplaceAll(out, "\\`", "") // escaped: a plain character
	rendered = regexp.MustCompile("(?s)````css\n.*?\n````").ReplaceAllString(rendered, "")
	rendered = regexp.MustCompile("````.*?````|`[^`]+`").ReplaceAllString(rendered, "")
	for _, bad := range []string{"<script", "<img", "](", "https://", "@everyone", "```", "\x1b", "\u202e", "<!--"} {
		if strings.Contains(rendered, bad) {
			t.Errorf("%q in\n%s", bad, rendered)
		}
	}
	for _, want := range []string{"99\\.99%", "Elements in the changed areas: 4 matched"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	r := hostileReport()
	for range 50 {
		r.Findings = append(r.Findings, r.Findings[0])
	}
	b.Reset()
	Markdown(&b, r)
	if !strings.Contains(b.String(), "31 more findings not listed") {
		t.Error("not capped")
	}
}

func TestText(t *testing.T) {
	var b bytes.Buffer
	if err := Text(&b, hostileReport()); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(b.String(), "\x1b\u202e") {
		t.Error("control characters reach the terminal")
	}
	for _, want := range []string{"99.99% similar, 1 finding", "in the changed areas: 4 matched", "cause ", "evidence ", "fix ", "resolved, 5 → 0"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("no %q in\n%s", want, b.String())
		}
	}
	b.Reset()
	Text(&b, &model.Report{Summary: model.Summary{Identical: true, Similarity: 1}, Options: model.DefaultOptions()})
	if !strings.HasPrefix(b.String(), "No visible differences") {
		t.Error(b.String())
	}
}

func TestJSON(t *testing.T) {
	var b bytes.Buffer
	if err := JSON(&b, hostileReport()); err != nil {
		t.Fatal(err)
	}
	var back model.Report
	if err := json.Unmarshal(b.Bytes(), &back); err != nil || back.Schema != "1.0" {
		t.Error(err)
	}
}
