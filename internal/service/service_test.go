package service

import (
	"strings"
	"testing"

	"github.com/cbspire/piper/internal/model"
)

func TestAllowInternal(t *testing.T) {
	operator := []string{"localhost:3000", "intranet"}
	got := func(asked []string, urls ...string) string {
		out, err := AllowInternal(operator, asked, urls...)
		if err != nil {
			return "refused"
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct {
		asked []string
		url   string
		want  string
	}{
		{nil, "https://target.example", ""},
		{nil, "http://localhost:3000/a", "localhost:3000"},
		{nil, "http://localhost:4000/a", ""},
		{nil, "http://intranet/", "intranet:80"},
		{[]string{"localhost:3000"}, "", "localhost:3000"},
		{[]string{"localhost"}, "", "refused"},
		{[]string{"localhost:3001"}, "", "refused"},
		{[]string{"intranet:8080"}, "", "intranet:8080"},
		{[]string{"169.254.169.254"}, "", "refused"},
	} {
		if g := got(c.asked, c.url); g != c.want {
			t.Errorf("%v %s: got %q, want %q", c.asked, c.url, g, c.want)
		}
	}
}

func TestParseViewport(t *testing.T) {
	for in, want := range map[string]model.Viewport{
		"desktop": model.Desktop, "Mobile": model.Mobile,
		"800x600":     {Name: "800x600", Width: 800, Height: 600, DPR: 1},
		"360x740@2.5": {Name: "360x740", Width: 360, Height: 740, DPR: 2.5},
	} {
		if got, err := ParseViewport(in); err != nil || got != want {
			t.Errorf("%s: %+v %v", in, got, err)
		}
	}
	for _, in := range []string{"800", "x", "800x", "-1x5", "800x600@", "800x600;rm"} {
		if _, err := ParseViewport(in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}
