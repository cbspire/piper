package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"text/tabwriter"

	"github.com/cbspire/piper/internal/capture"
	"github.com/cbspire/piper/internal/compact"
	"github.com/cbspire/piper/internal/report"
	"github.com/cbspire/piper/internal/service"
	"github.com/cbspire/piper/internal/store"
)

func (a *app) list(ctx context.Context, fs *flag.FlagSet, args []string) error {
	limit := fs.Int("limit", 20, "`number` of comparisons, the newest first")
	asJSON := fs.Bool("json", false, "print JSON")
	data := fs.String("data", "", "data `directory`, instead of PIPER_DATA")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if *limit < 1 || *limit > 999 {
		return usagef("--limit must be between 1 and 999")
	}
	st, err := a.openStore(ctx, *data, store.Options{})
	if err != nil {
		return err
	}
	defer st.Close()
	records, err := st.List(ctx, *limit+1, "") // one more tells whether there are others
	if err != nil {
		return err
	}
	more := len(records) > *limit
	records = records[:min(len(records), *limit)]
	if *asJSON {
		out := struct {
			Comparisons []compact.Comparison `json:"comparisons"`
			Truncated   bool                 `json:"truncated,omitempty"`
		}{[]compact.Comparison{}, more}
		for i := range records {
			out.Comparisons = append(out.Comparisons, compact.FromRecord(&records[i]))
		}
		return compact.Write(a.stdout, out)
	}
	if len(records) == 0 {
		fmt.Fprintln(a.stdout, "No comparisons yet.")
		return nil
	}
	w := tabwriter.NewWriter(a.stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tDATE\tSTATUS\tSIMILAR\tFINDINGS\tVIEWPORT\tREFERENCE\tTARGET")
	for _, r := range records {
		similar, findings := "-", "-"
		if r.Summary != nil {
			similar, findings = report.Percent(r.Summary.Similarity), fmt.Sprint(r.Summary.Findings)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, localTime(r.CreatedAt), r.Status, similar, findings,
			report.Clean(r.Viewport.Name), report.Clean(r.Reference), report.Clean(r.Target))
	}
	if more {
		a.note("There are older ones: --limit shows more.")
	}
	return w.Flush()
}

func notFound(id string, err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return codedError{"not_found", fmt.Sprintf("no comparison %s; \"piper list\" shows them", report.Clean(id))}
	}
	return err
}

// notReady explains why a comparison has no report.
func notReady(ctx context.Context, st *store.Store, id string, err error) error {
	if !errors.Is(err, store.ErrNotReady) {
		return notFound(id, err)
	}
	r, err := st.Get(ctx, id)
	if err != nil {
		return notFound(id, err)
	}
	msg := string(r.Status)
	if r.Error != "" {
		msg += ": " + report.Clean(r.Error)
	}
	return codedError{"not_ready", fmt.Sprintf("%s has no report, it is %s", r.ID, msg)}
}

const exportHelp = `
The html format is one interactive file with the screenshots in it.
`

func (a *app) export(ctx context.Context, fs *flag.FlagSet, args []string) error {
	format := fs.String("format", "html", "`format`: html, json, markdown or text")
	output := fs.String("output", "", "`file` to write, or - for standard output (default piper-ID with the extension)")
	force := fs.Bool("force", false, "replace the file if it exists")
	asJSON := fs.Bool("json", false, "print the path as JSON")
	data := fs.String("data", "", "data `directory`, instead of PIPER_DATA")
	pos, err := parse(fs, args, "ID")
	if err != nil {
		return err
	}
	ext := service.Extension(*format)
	if ext == "" {
		return usagef("--format must be html, json, markdown or text")
	}
	if *asJSON && *output == "-" {
		return usagef("--json prints the path of a file, so --output cannot be -")
	}
	st, err := a.openStore(ctx, *data, store.Options{})
	if err != nil {
		return err
	}
	defer st.Close()
	rep, err := st.Report(ctx, pos[0])
	if err != nil {
		return notReady(ctx, st, pos[0], err)
	}
	if *output == "-" {
		return service.Export(ctx, a.stdout, st, rep, *format)
	}
	path := *output
	if path == "" {
		path = "piper-" + rep.ID + "." + ext
	}
	if err := free(path, *force); err != nil {
		return err
	}
	var b bytes.Buffer
	if err := service.Export(ctx, &b, st, rep, *format); err != nil {
		return err
	}
	if err := writeAtomic(path, b.Bytes()); err != nil {
		return err
	}
	if *asJSON {
		return compact.Write(a.stdout, struct {
			Path   string `json:"path"`
			Format string `json:"format"`
			Bytes  int    `json:"bytes"`
		}{path, *format, b.Len()})
	}
	fmt.Fprintln(a.stdout, path)
	return nil
}

// free refuses to replace a file that was not asked for.
func free(path string, force bool) error {
	if _, err := os.Lstat(path); err == nil && !force {
		return codedError{"exists", path + " exists; --force replaces it"}
	}
	return nil
}

func (a *app) doctor(ctx context.Context, fs *flag.FlagSet, args []string) error {
	chrome := fs.String("chrome", "", "`path` of Chromium or Chrome, instead of searching for it")
	data := fs.String("data", "", "data `directory`, instead of PIPER_DATA")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "piper      %s\n", a.versionText())
	path, chromeErr := capture.FindChromium(*chrome)
	if chromeErr == nil {
		fmt.Fprintf(a.stdout, "chromium   %s\n", path)
		var b *capture.Browser
		if b, chromeErr = capture.Launch(ctx, capture.Config{ExecPath: path}); chromeErr == nil {
			fmt.Fprintf(a.stdout, "           starts, %s\n", b.Version())
			b.Close()
		}
	}
	if chromeErr != nil {
		fmt.Fprintf(a.stdout, "chromium   problem: %v\n", chromeErr)
	}
	st, dataErr := a.openStore(ctx, *data, store.Options{})
	if dataErr == nil {
		defer st.Close()
		probe := filepath.Join(st.Dir(), ".doctor-"+store.NewID())
		if dataErr = os.WriteFile(probe, nil, 0o600); dataErr == nil {
			dataErr = os.Remove(probe)
		}
		fmt.Fprintf(a.stdout, "data       %s\n", st.Dir())
	}
	if dataErr != nil {
		fmt.Fprintf(a.stdout, "data       problem: %v\n", dataErr)
	}
	if chromeErr != nil || dataErr != nil {
		return errors.New("piper cannot work until the problems above are solved")
	}
	return nil
}
