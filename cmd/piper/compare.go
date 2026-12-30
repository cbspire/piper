package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cbspire/piper/internal/compact"
	"github.com/cbspire/piper/internal/engine"
	"github.com/cbspire/piper/internal/model"
	"github.com/cbspire/piper/internal/netguard"
	"github.com/cbspire/piper/internal/service"
	"github.com/cbspire/piper/internal/store"
)

const compareHelp = `
The reference is the page that looks right, the target is the one to correct.
Flags can come before or after the URLs. The comparison is saved, and its id is
printed for the other commands.

Finding the differences does not try the proposed fixes. "piper verify ID" does
it later, and --verify at once.

  piper compare https://reference.example https://target.example
  piper compare https://reference.example https://target.example --viewport desktop,mobile --output out
  piper compare https://reference.example https://target.example --format json --max-diff 0.5

Without --output the report goes to standard output, in one format. With
--output the formats and the screenshots are written in the directory, in one
subdirectory for each viewport when there are several, and the text report is
printed. Progress goes to standard error.

--json prints a short summary with the id and the first findings, made for
programs. --format json is the full report.

--fail-on decides the exit code 1: "any" difference, only findings of a
severity or above (high, medium, low, info), or "none". With --max-diff alone,
only the percentage of changed pixels counts.

Headers and cookies on the command line end up in the shell history. With
--headers-file they are read from a file with one header on each line, for both
pages or for one of them:

  Accept-Language: en
  reference Authorization: Bearer ...
  target Cookie: session=...
`

var formats = []string{"text", "json", "html", "markdown"}

// credentialFlags collect headers and cookies, which go only to the page they
// belong to.
type credentialFlags struct {
	headers, cookies [3][]string // both, reference, target
	file             string
}

func (c *credentialFlags) add(fs *flag.FlagSet, sides ...int) {
	names := [3]string{"", "reference-", "target-"}
	whose := [3]string{"both pages", "the reference", "the target"}
	for _, i := range sides {
		fs.Var(list{&c.headers[i], false}, names[i]+"header", "`\"Name: value\"` sent to "+whose[i]+"; can be repeated")
		fs.Var(list{&c.cookies[i], false}, names[i]+"cookie", "`name=value` sent to "+whose[i]+"; can be repeated")
	}
	fs.StringVar(&c.file, "headers-file", "", "`file` with headers, to keep secrets out of the shell history")
}

func (c *credentialFlags) credentials() (ref, tgt model.Credentials, err error) {
	sides := [2]*model.Credentials{&ref, &tgt}
	set := func(which int, line string) error {
		name, value, ok := strings.Cut(line, ":")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !ok || name == "" {
			return usagef("a header must look like \"Name: value\"") // without repeating it: it can be a secret
		}
		for i, s := range sides {
			if which != 0 && which != i+1 {
				continue
			}
			if strings.EqualFold(name, "cookie") {
				for _, p := range strings.Split(value, ";") {
					if err := addCookie(s, strings.TrimSpace(p)); err != nil {
						return err
					}
				}
				continue
			}
			if s.Headers == nil {
				s.Headers = map[string]string{}
			}
			s.Headers[name] = value
		}
		return nil
	}
	if c.file != "" {
		f, err := os.Open(c.file)
		if err != nil {
			return ref, tgt, err
		}
		defer f.Close()
		scan := bufio.NewScanner(io.LimitReader(f, 1<<20))
		scan.Buffer(nil, 64<<10)
		for n := 1; scan.Scan(); n++ {
			line := strings.TrimSpace(scan.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			which := 0
			if word, rest, ok := strings.Cut(line, " "); ok && !strings.Contains(word, ":") {
				if which = slices.Index([]string{"", "reference", "target"}, strings.ToLower(word)); which < 1 {
					return ref, tgt, usagef("%s, line %d: expected \"Name: value\", or reference or target before it", c.file, n)
				}
				line = rest
			}
			if err := set(which, line); err != nil {
				return ref, tgt, usagef("%s, line %d: %v", c.file, n, err)
			}
		}
		if err := scan.Err(); err != nil {
			return ref, tgt, fmt.Errorf("%s: %w", c.file, err)
		}
	}
	for i := range 3 { // the ones for a single page win
		for _, h := range c.headers[i] {
			if err := set(i, h); err != nil {
				return ref, tgt, err
			}
		}
		for _, v := range c.cookies[i] {
			for side, s := range sides {
				if i == 0 || i == side+1 {
					if err := addCookie(s, v); err != nil {
						return ref, tgt, err
					}
				}
			}
		}
	}
	return ref, tgt, nil
}

func addCookie(c *model.Credentials, s string) error {
	name, value, ok := strings.Cut(s, "=")
	if !ok || name == "" {
		return usagef("a cookie must look like name=value")
	}
	c.Cookies = append(c.Cookies, model.Cookie{Name: name, Value: value})
	return nil
}

func parseRect(name, s string) (model.Rect, error) {
	var n [4]float64
	parts := strings.Split(s, ",")
	if len(parts) != 4 {
		return model.Rect{}, usagef("%s must be x,y,width,height", name)
	}
	for i, p := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return model.Rect{}, usagef("%s must be x,y,width,height", name)
		}
		n[i] = v
	}
	return model.Rect{X: n[0], Y: n[1], W: n[2], H: n[3]}, nil
}

// pageFlags decide how pages are loaded and compared.
func pageFlags(fs *flag.FlagSet, o *model.Options) {
	fs.Float64Var(&o.Threshold, "threshold", o.Threshold, "colour `distance` from 0 to 1 under which pixels are equal")
	fs.IntVar(&o.MinRegionArea, "min-region", o.MinRegionArea, "changed `pixels` under which an area is noise")
	fs.Var(list{&o.IgnoreSelectors, false}, "ignore", "CSS `selector` whose area is not compared; can be repeated")
	fs.Var(list{&o.HideSelectors, false}, "hide", "CSS `selector` to hide before the capture; can be repeated")
	fs.StringVar(&o.WaitUntil, "wait-until", o.WaitUntil, "`event` that ends the load: load or networkidle")
	fs.StringVar(&o.WaitSelector, "wait-selector", "", "CSS `selector` to wait for")
	fs.DurationVar(&o.WaitExtra, "wait", o.WaitExtra, "extra `time` before the capture")
	fs.DurationVar(&o.Timeout, "timeout", o.Timeout, "`time` for the whole comparison")
	fs.DurationVar(&o.NavTimeout, "nav-timeout", o.NavTimeout, "`time` to load each page")
	fs.StringVar(&o.ColorScheme, "color-scheme", o.ColorScheme, "`scheme` asked to the pages: light or dark")
	fs.StringVar(&o.UserAgent, "user-agent", "", "`text` of the User-Agent header")
	fs.StringVar(&o.Locale, "locale", "", "`language` of the browser, such as en-GB")
}

// limits decide whether a comparison passes.
type limits struct {
	failOn  string
	maxDiff float64 // percent, negative when not set
}

func (l limits) exceeded(r *model.Report) bool {
	if l.maxDiff >= 0 && (1-r.Summary.Similarity)*100 > l.maxDiff {
		return true
	}
	order := []model.Severity{model.SeverityHigh, model.SeverityMedium, model.SeverityLow, model.SeverityInfo}
	switch l.failOn {
	case "none":
		return false
	case "any":
		return !r.Summary.Identical
	}
	worst := slices.Index(order, model.Severity(l.failOn))
	return slices.ContainsFunc(r.Findings, func(f model.Finding) bool { return slices.Index(order, f.Severity) <= worst })
}

func (a *app) compare(ctx context.Context, fs *flag.FlagSet, args []string) error {
	o := model.DefaultOptions()
	var (
		viewports, formatList, regions []string
		output, data                   string
		noSave, quiet, asJSON          bool
		lim                            limits
		br                             browserFlags
		creds                          credentialFlags
	)
	fs.Var(list{&viewports, true}, "viewport", "desktop, mobile, WxH or WxH@DPR; repeat or separate with commas (default desktop)")
	fs.Var(list{&formatList, true}, "format", "text, json, html or markdown; several with --output")
	fs.StringVar(&output, "output", "", "`directory` for the reports and the screenshots")
	fs.Var(list{&regions, false}, "ignore-region", "`x,y,w,h` of the reference not compared, in CSS pixels; can be repeated")
	fs.BoolVar(&o.CheckStability, "check-stability", false, "load each page twice and leave out what the server changes between visits, such as random links")
	pageFlags(fs, &o)
	fs.BoolVar(&o.Verify, "verify", false, "also try the proposed fixes in the browser, which takes longer")
	fs.DurationVar(&o.VerifyBudget, "verify-budget", o.VerifyBudget, "`time` after which no other fix is tried")
	fs.BoolVar(&asJSON, "json", false, "print a short summary as JSON")
	fs.StringVar(&lim.failOn, "fail-on", "", "`level` that gives exit code 1: any, high, medium, low, info or none (default any)")
	fs.Float64Var(&lim.maxDiff, "max-diff", -1, "`percent` of changed pixels over which the exit code is 1")
	fs.BoolVar(&noSave, "no-save", false, "do not add the comparison to the history")
	fs.StringVar(&data, "data", "", "data `directory`, instead of PIPER_DATA")
	fs.BoolVar(&quiet, "quiet", false, "no progress, and no text report with --output")
	creds.add(fs, 0, 1, 2)
	br.add(fs)
	fs.Lookup("max-diff").DefValue = "" // -1 means not set
	urls, err := parse(fs, args, "REFERENCE", "TARGET")
	if err != nil {
		return err
	}

	// Everything is validated before a browser starts.
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if lim.failOn == "" {
		lim.failOn = "any"
		if set["max-diff"] {
			lim.failOn = "none"
		}
	}
	if !slices.Contains([]string{"any", "none", "high", "medium", "low", "info"}, lim.failOn) {
		return usagef("--fail-on must be any, high, medium, low, info or none")
	}
	if set["max-diff"] && !(lim.maxDiff >= 0 && lim.maxDiff <= 100) {
		return usagef("--max-diff must be between 0 and 100")
	}
	for i, u := range urls {
		if err := engine.ValidateURL(u); err != nil {
			return usagef("%s: %v", [2]string{"reference", "target"}[i], err)
		}
	}
	for _, r := range regions {
		rect, err := parseRect("--ignore-region", r)
		if err != nil {
			return err
		}
		o.IgnoreRegions = append(o.IgnoreRegions, rect)
	}
	if o.Reference, o.Target, err = creds.credentials(); err != nil {
		return err
	}
	o.AllowInternal = br.allowInternal
	if len(viewports) == 0 {
		viewports = []string{"desktop"}
	}
	group := engine.NewID()
	var requests []engine.Request
	for _, s := range viewports {
		if o.Viewport, err = service.ParseViewport(s); err != nil {
			return usageError{err.Error()}
		}
		if err := engine.ValidateOptions(o); err != nil {
			return usageError{err.Error()}
		}
		requests = append(requests, engine.Request{ID: engine.NewID(), Group: group, Reference: urls[0], Target: urls[1], Options: o})
	}
	if asJSON && len(formatList) > 0 && output == "" {
		return usagef("use --json for the summary or --format for the report, not both")
	}
	if len(formatList) == 0 {
		formatList = []string{"text"}
		if output != "" {
			formatList = []string{"json", "html"}
		}
	}
	for _, f := range formatList {
		if !slices.Contains(formats, f) {
			return usagef("--format must be text, json, html or markdown")
		}
	}
	if output == "" && len(formatList) > 1 {
		return usagef("several formats need --output")
	}
	if output == "" && formatList[0] == "html" && len(requests) > 1 {
		return usagef("html for several viewports needs --output")
	}

	eng, err := a.engine(br)
	if err != nil {
		return err
	}
	var st *store.Store
	if !noSave {
		if st, err = a.openStore(ctx, data, store.Options{}); err != nil {
			return fmt.Errorf("%w (--no-save does without it)", err)
		}
		defer st.Close()
	}
	if output != "" {
		if err := os.MkdirAll(output, 0o755); err != nil {
			return err
		}
	}

	results := make([]*engine.Result, len(requests))
	errs := make([]error, len(requests))
	var wg sync.WaitGroup
	var mu sync.Mutex
	for i, q := range requests {
		q.Progress = func(stage string) {
			if !quiet {
				mu.Lock()
				defer mu.Unlock()
				a.note("%s: %s", q.Options.Viewport.Name, stage)
			}
		}
		wg.Go(func() { results[i], errs[i] = a.runOne(ctx, eng, st, q) })
	}
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}

	different := false
	names := directoryNames(requests)
	for i, res := range results {
		if res == nil {
			continue
		}
		different = different || lim.exceeded(res.Report)
		if output != "" {
			dir := output
			if len(results) > 1 {
				dir = filepath.Join(output, names[i])
			}
			if err := writeOutput(dir, res, formatList); err != nil {
				return err
			}
		}
	}
	switch {
	case asJSON:
		if err := a.summary(ctx, st, requests, results, errs, output); err != nil {
			return err
		}
	case output == "":
		if err := a.print(results, formatList[0]); err != nil {
			return err
		}
	case !quiet:
		if err := a.print(results, "text"); err != nil {
			return err
		}
		a.note("Written to %s", output)
	}
	if st != nil && !asJSON {
		// Part of the result, unless that must stay a valid document.
		text := output == "" && formatList[0] == "text" || output != "" && !quiet
		for _, r := range results {
			switch {
			case r == nil:
			case text:
				fmt.Fprintf(a.stdout, "\nid %s\n", r.Report.ID)
			case !quiet:
				a.note("id %s", r.Report.ID)
			}
		}
	}

	var failed []error
	for i, err := range errs {
		if err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", requests[i].Options.Viewport.Name, withHint(err, urls)))
		}
	}
	if len(failed) > 0 {
		return errors.Join(failed...)
	}
	if different {
		return errDifferent
	}
	return nil
}

// summary prints what --json promises: one entry for each viewport, also for
// those that failed.
func (a *app) summary(ctx context.Context, st *store.Store, requests []engine.Request, results []*engine.Result, errs []error, output string) error {
	out := struct {
		Group       string               `json:"group"`
		Saved       bool                 `json:"saved"`
		Output      string               `json:"output,omitempty"`
		Comparisons []compact.Comparison `json:"comparisons"`
	}{requests[0].Group, st != nil, output, nil}
	for i, q := range requests {
		rec := service.NewRecord(q, "")
		if st != nil {
			saved, err := st.Get(ctx, q.ID)
			if err != nil {
				return err
			}
			rec = saved
		}
		rec.Stage = ""
		if results[i] == nil {
			rec.Status, rec.Error = store.Failed, errs[i].Error()
			out.Comparisons = append(out.Comparisons, compact.FromRecord(rec))
			continue
		}
		rec.Status = store.Done
		if rec.CreatedAt.IsZero() {
			rec.CreatedAt = results[i].Report.CreatedAt
		}
		out.Comparisons = append(out.Comparisons, compact.WithReport(rec, results[i].Report, 5))
	}
	return compact.Write(a.stdout, out)
}

func (a *app) runOne(ctx context.Context, eng service.Engine, st *store.Store, q engine.Request) (*engine.Result, error) {
	if st == nil {
		return eng.Compare(ctx, q)
	}
	if err := st.Create(context.WithoutCancel(ctx), service.NewRecord(q, "")); err != nil {
		return nil, err
	}
	return service.Run(ctx, eng, st, q, slog.New(slog.DiscardHandler)) // the error is printed by the caller
}

// withHint says how to reach an internal host, which is the usual surprise.
func withHint(err error, urls []string) error {
	if !errors.Is(err, netguard.ErrBlocked) {
		return err
	}
	host := service.HostPort(urls[1])
	if strings.HasPrefix(err.Error(), "reference") {
		host = service.HostPort(urls[0])
	}
	return fmt.Errorf("%w\nIf you trust it, add --allow-internal %s", err, host)
}

// directoryNames gives every viewport its own name.
func directoryNames(requests []engine.Request) []string {
	var out []string
	for _, q := range requests {
		v := q.Options.Viewport
		name := v.Name
		if v != model.Desktop && v != model.Mobile {
			name = fmt.Sprintf("%dx%d", v.Width, v.Height)
			if v.DPR != 1 {
				name += fmt.Sprintf("@%g", v.DPR)
			}
		}
		for base, n := name, 2; slices.Contains(out, name); n++ {
			name = fmt.Sprintf("%s-%d", base, n)
		}
		out = append(out, name)
	}
	return out
}

func (a *app) print(results []*engine.Result, format string) error {
	var reports []*model.Report
	var images map[string][]byte
	for _, r := range results {
		if r == nil {
			continue
		}
		reports = append(reports, r.Report)
		if format == "html" {
			var err error
			if images, err = encode(r); err != nil {
				return err
			}
		}
	}
	if format == "json" && len(results) > 1 {
		e := json.NewEncoder(a.stdout)
		e.SetIndent("", "  ")
		return e.Encode(reports)
	}
	for i, r := range reports {
		if i > 0 {
			fmt.Fprintln(a.stdout)
		}
		if err := service.Render(a.stdout, r, images, format); err != nil {
			return err
		}
	}
	return nil
}

func encode(r *engine.Result) (map[string][]byte, error) {
	out := map[string][]byte{}
	for name, img := range r.Images {
		var b bytes.Buffer
		if err := store.EncodePNG(&b, img); err != nil {
			return nil, err
		}
		out[name] = b.Bytes()
	}
	return out, nil
}

func writeOutput(dir string, r *engine.Result, formats []string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	images, err := encode(r)
	if err != nil {
		return err
	}
	for name, b := range images {
		if err := writeAtomic(filepath.Join(dir, name), b); err != nil {
			return err
		}
	}
	for _, f := range formats {
		var b bytes.Buffer
		if err := service.Render(&b, r.Report, images, f); err != nil {
			return err
		}
		if err := writeAtomic(filepath.Join(dir, "report."+service.Extension(f)), b.Bytes()); err != nil {
			return err
		}
	}
	return nil
}

func writePNG(path string, img image.Image) error {
	var b bytes.Buffer
	if err := store.EncodePNG(&b, img); err != nil {
		return err
	}
	return writeAtomic(path, b.Bytes())
}

func writeAtomic(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".piper-*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	err = errors.Join(err, f.Chmod(0o644), f.Close())
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

const timeLayout = "2006-01-02 15:04"

func localTime(t time.Time) string { return t.Local().Format(timeLayout) }
