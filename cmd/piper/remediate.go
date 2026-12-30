package main

import (
	"bytes"
	"context"
	"flag"
	"io"
	"os"
	"path/filepath"

	"github.com/cbspire/piper/internal/compact"
	"github.com/cbspire/piper/internal/engine"
	"github.com/cbspire/piper/internal/model"
	"github.com/cbspire/piper/internal/remediate"
	"github.com/cbspire/piper/internal/service"
)

const remediateHelp = `
Finds the root causes on every page and viewport, tries their fixes one at a
time in a temporary browser, and keeps a fix only when the result gets closer
to the reference and no page gets worse. After each one the pages are analysed
again. The site is never changed.

  piper remediate https://reference.example https://target.example --viewport desktop,mobile
  piper remediate https://reference.example https://target.example --page /about --validate-page /contact --output out

The pages of the two URLs are always used. --page adds the same path of both
sites. --validate-page adds one that suggests no fix, but where a fix must do no
harm. Up to 16 pages, counting each viewport.

With --output the directory gets patch.css (only when there is a patch),
remediation.json and remediation.md. Without it, the report is printed.

Only fixes whose selector was found to be safe are tried. Limits are counts, not
time, so the same pages give the same patch.

The exit code is 0 when the patch improves the pages, and 1 when no reliable
fix was found.
`

var remediationFiles = []string{"patch.css", "remediation.json", "remediation.md"}

func (a *app) remediate(ctx context.Context, fs *flag.FlagSet, args []string) error {
	q := remediate.Request{Options: model.DefaultOptions()}
	var (
		viewports     []string
		output        string
		asJSON, force bool
		quiet, timed  bool
		br            browserFlags
		creds         credentialFlags
	)
	fs.Var(list{&q.Pages, false}, "page", "`path` of another page of both sites, such as /about; can be repeated")
	fs.Var(list{&q.ValidatePages, false}, "validate-page", "`path` of a page where a fix must do no harm; can be repeated")
	fs.Var(list{&viewports, true}, "viewport", "desktop, mobile, WxH or WxH@DPR; repeat or separate with commas (default desktop)")
	fs.IntVar(&q.MaxIterations, "max-iterations", remediate.DefaultIterations, "`number` of fixes to try")
	fs.IntVar(&q.Concurrency, "concurrency", remediate.DefaultConcurrency, "`number` of pages, counting each viewport, to work on at the same time")
	fs.StringVar(&output, "output", "", "`directory` for the patch and the log")
	fs.BoolVar(&force, "force", false, "replace the files of an earlier run in --output")
	fs.BoolVar(&asJSON, "json", false, "print a summary with the CSS as JSON")
	fs.BoolVar(&quiet, "quiet", false, "no progress")
	fs.BoolVar(&timed, "timings", false, "say on standard error where the time went")
	pageFlags(fs, &q.Options)
	creds.add(fs, 0, 1, 2)
	br.add(fs)
	urls, err := parse(fs, args, "REFERENCE", "TARGET")
	if err != nil {
		return err
	}
	for i, u := range urls {
		if err := engine.ValidateURL(u); err != nil {
			return usagef("%s: %v", [2]string{"reference", "target"}[i], err)
		}
	}
	q.ID, q.Reference, q.Target = engine.NewID(), urls[0], urls[1]
	if q.Options.Reference, q.Options.Target, err = creds.credentials(); err != nil {
		return err
	}
	q.Options.AllowInternal = br.allowInternal
	if len(viewports) == 0 {
		viewports = []string{"desktop"}
	}
	for _, s := range viewports {
		v, err := service.ParseViewport(s)
		if err != nil {
			return usageError{err.Error()}
		}
		q.Viewports = append(q.Viewports, v)
	}
	if q.MaxIterations < 1 {
		return usagef("--max-iterations must be between 1 and %d", remediate.MaxIterations)
	}
	if q.Concurrency < 1 || q.Concurrency > remediate.MaxConcurrency {
		return usagef("--concurrency must be between 1 and %d", remediate.MaxConcurrency)
	}
	if err := q.Validate(); err != nil {
		return usageError{err.Error()}
	}
	if output != "" { // before the browser works for nothing
		for _, name := range remediationFiles {
			if err := free(filepath.Join(output, name), force); err != nil {
				return err
			}
		}
		if err := os.MkdirAll(output, 0o755); err != nil {
			return err
		}
	}
	br.concurrency = 1 // one browser, with every page
	eng, err := a.engine(br)
	if err != nil {
		return err
	}
	q.Progress = func(s string) {
		if !quiet {
			a.note("%s", s)
		}
	}
	log, err := a.remediator(eng, a.versionText())(ctx, q)
	if err != nil {
		return err
	}
	if timed {
		for _, t := range log.Timings {
			a.note("%8.1f s %6d  %s", t.Total.Seconds(), t.Count, t.Name)
		}
	}
	if output != "" {
		if err := writeRemediation(output, log); err != nil {
			return err
		}
	}
	switch {
	case asJSON:
		s := compact.FromRemediation(log)
		if output != "" {
			s.Output = output
		}
		err = compact.Write(a.stdout, s)
	case output != "":
		_, err = io.WriteString(a.stdout, compact.FromRemediation(log).Text()+"Files are in "+output+"\n")
	default:
		err = log.Markdown(a.stdout)
	}
	if err == nil && !log.Improved {
		err = errDifferent
	}
	return err
}

func writeRemediation(dir string, log *remediate.Log) error {
	var full, text bytes.Buffer
	if err := log.JSON(&full); err != nil {
		return err
	}
	if err := log.Markdown(&text); err != nil {
		return err
	}
	for name, b := range map[string][]byte{"remediation.json": full.Bytes(), "remediation.md": text.Bytes()} {
		if err := writeAtomic(filepath.Join(dir, name), b); err != nil {
			return err
		}
	}
	patch := filepath.Join(dir, "patch.css")
	if log.Improved {
		return writeAtomic(patch, []byte(log.CSS))
	}
	// With --force, a patch of an earlier run would look like the result.
	if err := os.Remove(patch); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
