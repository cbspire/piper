package capture

import (
	"fmt"
	"strings"
	"testing"

	"github.com/cbspire/piper/internal/model"
)

func TestRules(t *testing.T) {
	t.Parallel()
	sheet := `:root { --gap: 12px; --brand: var(--base, teal); --base: rgb(9, 9, 9) }
body { color: navy; font: 16px/20px serif }
.box { padding: 5px }
div.box { padding-left: var(--gap) }
#a { padding: 7px 8px; margin: var(--gap) auto; background: var(--brand); colr: red }
.box { padding-top: 9px !important; color: green }
@media (min-width: 100px) { .box { border-width: 3px } }
@media (min-width: 9000px) { .box { border-width: 4px } }
@layer low, high;
@layer high { #a { letter-spacing: 4px; word-spacing: 4px !important } }
@layer low { #a { letter-spacing: 3px; word-spacing: 3px !important } }
.box { letter-spacing: 1px }
.box { word-spacing: 1px !important }
.outer { & .inner, & .other { text-indent: 2px } }
.para { font-size: 18px; margin-inline-start: 6px }
.box::before { content: "x"; color: red }
.keep { white-space: nowrap; border-top-width: inherit }
`
	page := `<!doctype html><link rel=stylesheet href="/main.css">
<style>
  h1 { color: red }
  .late { gap: 1px var(--missing, 4px) }
</style>
<div class="outer para"><div id=a class="box inner late" style="width: 50px; color: blue !important">text <b id=b>bold</b></div></div>
<h1 id=h>Title</h1><div style="border-top-width: 5px; white-space: pre"><p id=k class=keep>k</p></div><img id=i width=30 height=20>`
	base := site(t, map[string]string{"/": page, "/main.css": sheet})
	s := open(t, testBrowser(t), base+"/", func() model.Options { o := quick(); o.HideSelectors = []string{"#h"}; return o }(), model.Credentials{})
	if _, err := s.Rules(t.Context(), 1, []string{"color"}); err == nil {
		t.Error("Rules works before Capture")
	}
	p, _ := capturePage(t, s)

	show := func(rules []model.Rule) string {
		var out []string
		for _, r := range rules {
			line := fmt.Sprintf("%s{%s:%s}", r.Selector, r.Property, r.Value)
			if r.Important {
				line += "!"
			}
			if r.Resolved != "" {
				line += "=" + r.Resolved
			}
			if r.Media != "" {
				line += "@" + r.Media
			}
			if r.Inherited != "" {
				line += "<" + r.Inherited
			}
			if !r.Active {
				line += " off"
			}
			out = append(out, line)
		}
		return strings.Join(out, "; ")
	}
	text := find(t, p, func(n *model.Node) bool { return n.Text == "bold" })
	pseudo := find(t, p, func(n *model.Node) bool { return n.Kind == model.KindPseudo })
	for _, c := range []struct {
		node *model.Node
		prop string
		want string
	}{
		{byID(t, p, "a"), "padding-left", "#a{padding:7px 8px}; div.box{padding-left:var(--gap)}=12px off; .box{padding:5px} off"},
		{byID(t, p, "a"), "padding-top", ".box{padding-top:9px}!; #a{padding:7px 8px} off; .box{padding:5px} off"},
		{byID(t, p, "a"), "margin-top", "#a{margin:var(--gap) auto}=12px auto"},
		{byID(t, p, "a"), "background-color", "#a{background:var(--brand)}=rgb(9, 9, 9)"},
		{byID(t, p, "a"), "width", "element.style{width:50px}"},
		{byID(t, p, "a"), "color", "element.style{color:blue}!; .box{color:green} off; body{color:navy}<body off"},
		{byID(t, p, "a"), "border-top-width", ".box{border-width:3px}@(min-width: 100px)"},
		{byID(t, p, "a"), "text-indent", ".outer .inner, .outer .other{text-indent:2px}"},
		{byID(t, p, "a"), "column-gap", ".late{gap:1px var(--missing, 4px)}=1px 4px"},
		{byID(t, p, "a"), "letter-spacing", ".box{letter-spacing:1px}; #a{letter-spacing:4px} off; #a{letter-spacing:3px} off"},
		{byID(t, p, "a"), "word-spacing", "#a{word-spacing:3px}!; #a{word-spacing:4px}! off; .box{word-spacing:1px}! off"},
		{byID(t, p, "a"), "font-size", ".para{font-size:18px}<div.outer; body{font:16px/20px serif}<body off"},
		{text, "color", "element.style{color:blue}!<#a; .box{color:green}<#a off; body{color:navy}<body off"},
		{byID(t, p, "b"), "padding-left", ""},
		{byID(t, p, "h"), "color", "h1{color:red}; body{color:navy}<body off"},
		// The browser gives h1 its own size, so what body sets is not active.
		{byID(t, p, "h"), "font-size", "body{font:16px/20px serif}<body off"},
		{byID(t, p, "h"), "visibility", ""},
		{byID(t, p, "k"), "white-space", ".keep{white-space:nowrap}; element.style{white-space:pre}<div:nth-of-type(2) off"},
		{byID(t, p, "k"), "border-top-width", ".keep{border-top-width:inherit}; element.style{border-top-width:5px}<div:nth-of-type(2)"},
		{byID(t, p, "i"), "width", "element.attributes{width:30px}"},
		{pseudo, "color", ".box::before{color:red}; element.style{color:blue}!<#a off; .box{color:green}<#a off; body{color:navy}<body off"},
	} {
		rules, err := s.Rules(t.Context(), c.node.BackendID, []string{c.prop})
		if err != nil {
			t.Fatal(err)
		}
		got := strings.ReplaceAll(show(rules), "<body > ", "<")
		if got != c.want {
			t.Errorf("%s of %s:\n got %s\nwant %s", c.prop, c.node.Selector, got, c.want)
		}
	}

	parent := find(t, p, func(n *model.Node) bool { return n.Attrs["class"] == "outer para" })
	rules, err := s.Rules(t.Context(), parent.BackendID, []string{"margin-left", "font-size", "margin-left"})
	if err != nil || show(rules) != ".para{margin-inline-start:6px}; .para{font-size:18px}; body{font:16px/20px serif}<body off" {
		t.Errorf("several properties: %s (%v)", show(rules), err)
	}

	// Positions, 1-based, checked against the source.
	for prop, file := range map[string]string{"padding-left": "/main.css", "border-top-width": "/main.css", "column-gap": "/"} {
		rules, err := s.Rules(t.Context(), byID(t, p, "a").BackendID, []string{prop})
		if err != nil || len(rules) == 0 {
			t.Fatal(rules, err)
		}
		r := rules[0]
		body := map[string]string{"/": page, "/main.css": sheet}[file]
		if r.Source != base+file || r.Line < 1 {
			t.Errorf("%s: source %s:%d:%d", prop, r.Source, r.Line, r.Column)
			continue
		}
		if line := strings.Split(body, "\n")[r.Line-1]; !strings.HasPrefix(line[r.Column-1:], r.Property+":") {
			t.Errorf("%s: %d:%d is %q", prop, r.Line, r.Column, line[r.Column-1:])
		}
	}
	if _, err := s.Rules(t.Context(), 999999, []string{"color"}); err == nil {
		t.Error("unknown node accepted")
	}
}

func TestResolveCycle(t *testing.T) {
	c := newCascade(&matchedStyles{Inline: &cssStyle{Properties: []cssProperty{
		{Name: "--a", Value: "var(--b)"}, {Name: "--b", Value: "var(--a)"}, {Name: "--c", Value: "calc(var(--d, var(--e, 1px)) + 2px)"},
	}}})
	c.resolve("var(--a)", 0, 0) // must end
	if got := c.resolve("a var(--c) b", 0, 0); got != "a calc(1px + 2px) b" {
		t.Error(got)
	}
	if got := c.resolve("var(--none) var(", 0, 0); got != "var(--none) var(" {
		t.Error(got)
	}
}
