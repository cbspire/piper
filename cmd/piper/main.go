// Command piper compares two web pages visually and explains the differences
// in CSS terms.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/cbspire/piper/internal/compact"
	"github.com/cbspire/piper/internal/engine"
	"github.com/cbspire/piper/internal/netguard"
	"github.com/cbspire/piper/internal/remediate"
	"github.com/cbspire/piper/internal/service"
	"github.com/cbspire/piper/internal/store"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = ""

// Exit codes, documented in the help.
const (
	exitOK          = 0
	exitDifferent   = 1
	exitUsage       = 2
	exitFailed      = 3
	exitInterrupted = 130
)

// usageError is a mistake in the arguments.
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

func usagef(format string, a ...any) error { return usageError{fmt.Sprintf(format, a...)} }

// errDifferent ends a command that worked and found differences.
var errDifferent = errors.New("differences found")

type app struct {
	stdin          io.Reader
	stdout, stderr io.Writer
	getenv         func(string) string
	newEngine      func(engine.Config) service.Engine
	remediator     func(e service.Engine, version string) remediate.Runner
	json           bool // errors are JSON, and there is no progress
}

// note writes progress and hints, which are only for people.
func (a *app) note(format string, args ...any) {
	if !a.json {
		fmt.Fprintf(a.stderr, format+"\n", args...)
	}
}

// fail reports an error on standard error.
func (a *app) fail(code, message, hint string) {
	if a.json {
		e := json.NewEncoder(a.stderr)
		e.SetEscapeHTML(false)
		e.Encode(struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}{message, code})
		return
	}
	fmt.Fprintf(a.stderr, "piper: %s\n%s", message, hint)
}

// codedError has the code of an error that no package defines.
type codedError struct{ code, msg string }

func (e codedError) Error() string { return e.msg }

// codeOf names the errors for programs. The names are documented in the help
// for agents.
func codeOf(err error) string {
	var coded codedError
	var side *compact.SideError
	switch {
	case errors.As(err, &coded):
		return coded.code
	case errors.Is(err, store.ErrNotFound), errors.Is(err, engine.ErrNoFinding), errors.Is(err, compact.ErrNoRegion):
		return "not_found"
	case errors.Is(err, store.ErrNotReady):
		return "not_ready"
	case errors.Is(err, store.ErrVerifying), errors.Is(err, store.ErrBusy):
		return "busy"
	case errors.Is(err, engine.ErrNoCSS):
		return "no_fix"
	case errors.Is(err, engine.ErrTargetChanged):
		return "target_changed"
	case errors.As(err, &side):
		return "other_side"
	case errors.Is(err, netguard.ErrBlocked):
		return "blocked"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	}
	return "failed"
}

type command struct {
	name, args, summary, details string
	run                          func(a *app, ctx context.Context, fs *flag.FlagSet, args []string) error
}

var commands []command

func init() { // here because help refers to the list
	commands = []command{
		{"compare", "REFERENCE TARGET", "compare two pages", compareHelp, (*app).compare},
		{"verify", "ID [FINDING]", "try the proposed fixes, or your own CSS, in a browser", verifyHelp, (*app).verify},
		{"remediate", "REFERENCE TARGET", "build one CSS patch, measured on several pages", remediateHelp, (*app).remediate},
		{"list", "", "list the stored comparisons", "", (*app).list},
		{"show", "ID [FINDING]", "list the findings of a comparison, or inspect one", showHelp, (*app).show},
		{"fix", "ID [FINDING]", "print the CSS to correct the target", fixHelp, (*app).fix},
		{"screenshot", "ID [FINDING|REGION]", "cut a stored screenshot to a file", screenshotHelp, (*app).screenshot},
		{"export", "ID", "write a stored comparison to a file", exportHelp, (*app).export},
		{"serve", "", "start the web interface and its API", serveHelp, (*app).serve},
		{"mcp", "", "serve coding agents over the Model Context Protocol", mcpHelp, (*app).mcp},
		{"doctor", "", "check Chromium and the data directory", "", (*app).doctor},
		{"version", "", "print the version", "", (*app).version},
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// A second Ctrl+C ends the process at once.
	context.AfterFunc(ctx, stop)
	a := &app{
		stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr, getenv: os.Getenv,
		newEngine: func(c engine.Config) service.Engine { return engine.New(c) },
		remediator: func(e service.Engine, version string) remediate.Runner {
			return remediate.With(e.(*engine.Engine), version)
		},
	}
	limitMemory(os.Getenv)
	os.Exit(a.main(ctx, os.Args[1:]))
}

// limitMemory collects garbage earlier than usual. Most of the memory is
// pictures of tens of megabytes that live for a moment, and are cheap to
// collect. The variables of the Go runtime win.
func limitMemory(getenv func(string) string) {
	if getenv("GOGC") == "" && getenv("GOMEMLIMIT") == "" {
		debug.SetGCPercent(25)
	}
}

func (a *app) main(ctx context.Context, args []string) int {
	if len(args) == 0 {
		a.help(a.stderr)
		return exitUsage
	}
	name, rest := args[0], args[1:]
	switch name {
	case "-h", "--help", "-help":
		a.help(a.stdout)
		return exitOK
	case "--version", "-version":
		name = "version"
	case "help":
		if len(rest) == 0 {
			a.help(a.stdout)
			return exitOK
		}
		if rest[0] == "agents" {
			fmt.Fprint(a.stdout, strings.TrimLeft(agentsHelp, "\n"))
			return exitOK
		}
		name, rest = rest[0], []string{"-h"}
	}
	for _, c := range commands {
		if c.name == name {
			return a.exec(ctx, c, rest)
		}
	}
	a.json = wantsJSON(rest)
	a.fail("usage", fmt.Sprintf("unknown command %q", name), "Run \"piper help\" for the list.\n")
	return exitUsage
}

func (a *app) exec(ctx context.Context, c command, args []string) int {
	fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard) // errors are printed below, once
	fs.Usage = func() {}
	a.json = wantsJSON(args) // also for a mistake in the other flags
	err := c.run(a, ctx, fs, args)
	var usage usageError
	switch {
	case err == nil:
		return exitOK
	case errors.Is(err, flag.ErrHelp):
		usageLine := "piper " + c.name + " [flags]"
		if c.args != "" {
			usageLine = "piper " + c.name + " " + c.args + " [flags]"
		}
		fmt.Fprintf(a.stdout, "%s\n\nUsage: %s\n", upperFirst(c.summary)+".", usageLine)
		if c.details != "" {
			fmt.Fprintf(a.stdout, "\n%s\n", strings.TrimSpace(c.details))
		}
		hasFlags := false
		fs.VisitAll(func(*flag.Flag) { hasFlags = true })
		if hasFlags {
			fmt.Fprintln(a.stdout, "\nFlags:")
			printFlags(a.stdout, fs)
		}
		return exitOK
	case errors.Is(err, errDifferent):
		return exitDifferent
	case errors.As(err, &usage):
		a.fail("usage", usage.msg, fmt.Sprintf("Run \"piper help %s\" for the usage.\n", c.name))
		return exitUsage
	case ctx.Err() != nil:
		a.fail("interrupted", "interrupted", "")
		return exitInterrupted
	}
	a.fail(codeOf(err), err.Error(), "")
	return exitFailed
}

// wantsJSON looks for --json before the flags are parsed.
func wantsJSON(args []string) bool {
	for _, s := range args {
		switch s {
		case "--":
			return false
		case "--json", "-json", "--json=true", "-json=true":
			return true
		}
	}
	return false
}

func upperFirst(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

func printFlags(w io.Writer, fs *flag.FlagSet) {
	fs.VisitAll(func(f *flag.Flag) {
		kind, usage := flag.UnquoteUsage(f)
		line := "  --" + f.Name
		if kind != "" {
			line += " " + kind
		}
		if f.DefValue != "" && f.DefValue != "false" && f.DefValue != "[]" && f.DefValue != "0" {
			usage += " (default " + f.DefValue + ")"
		}
		fmt.Fprintf(w, "%-34s %s\n", line, usage)
	})
}

func (a *app) help(w io.Writer) {
	fmt.Fprint(w, "Piper compares two web pages visually and explains the differences in CSS terms.\n\nUsage: piper COMMAND [arguments] [flags]\n\nCommands:\n")
	for _, c := range commands {
		fmt.Fprintf(w, "  %-10s %s\n", c.name, c.summary)
	}
	fmt.Fprint(w, `
Example:
  piper compare https://reference.example https://target.example --viewport desktop,mobile
  piper verify ID
  piper fix ID > corrections.css

Exit codes:
  0    done, and within the limits
  1    compare found differences over the limits, or verify or remediate improved nothing
  2    wrong arguments
  3    the command failed
  130  interrupted

Environment:
  PIPER_DATA   directory of the history
  PIPER_TOKEN  token for serve and mcp --http

Run "piper help COMMAND" for the flags of a command, and "piper help agents" for
the use by a coding agent or a script.
`)
}

// parse accepts flags before, between and after the positional arguments. The
// name of an optional argument is in brackets, and it can only be the last.
func parse(fs *flag.FlagSet, args []string, positional ...string) ([]string, error) {
	var out []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err
			}
			return nil, usageError{err.Error()}
		}
		rest := fs.Args()
		if used := len(args) - len(rest); used > 0 && args[used-1] == "--" {
			out = append(out, rest...)
			break
		}
		if len(rest) == 0 {
			break
		}
		out, args = append(out, rest[0]), rest[1:]
	}
	least := len(positional)
	if least > 0 && strings.HasPrefix(positional[least-1], "[") {
		least--
	}
	if len(out) < least || len(out) > len(positional) {
		if len(positional) == 0 {
			return nil, usagef("unexpected argument %q", out[0])
		}
		return nil, usagef("expected %s, got %d arguments", strings.Join(positional, " and "), len(out))
	}
	return out, nil
}

// list is a flag that can be repeated or hold several values.
type list struct {
	values *[]string
	comma  bool
}

func (l list) String() string { return "" }
func (l list) Set(s string) error {
	if !l.comma {
		*l.values = append(*l.values, s)
		return nil
	}
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			*l.values = append(*l.values, v)
		}
	}
	return nil
}

func (a *app) versionText() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" && len(s.Value) >= 12 {
				return "dev-" + s.Value[:12]
			}
		}
	}
	return "dev"
}

func (a *app) version(_ context.Context, fs *flag.FlagSet, args []string) error {
	if _, err := parse(fs, args); err != nil {
		return err
	}
	fmt.Fprintln(a.stdout, "piper", a.versionText())
	return nil
}

func (a *app) dataDir(flagValue string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}
	if d := a.getenv("PIPER_DATA"); d != "" {
		return d, nil
	}
	return store.DefaultDir()
}

func (a *app) openStore(ctx context.Context, dir string, o store.Options) (*store.Store, error) {
	d, err := a.dataDir(dir)
	if err != nil {
		return nil, err
	}
	o.Dir = d
	s, err := store.Open(ctx, o)
	if err != nil {
		return nil, fmt.Errorf("the history cannot be opened: %w", err)
	}
	return s, nil
}

// browserFlags are common to the commands that open pages.
type browserFlags struct {
	chrome        string
	noSandbox     bool
	allowInternal []string
	concurrency   int
}

func (b *browserFlags) add(fs *flag.FlagSet) {
	fs.StringVar(&b.chrome, "chrome", "", "`path` of Chromium or Chrome, instead of searching for it")
	fs.BoolVar(&b.noSandbox, "no-sandbox", false, "run Chromium without its sandbox; only for containers that cannot have one")
	fs.Var(list{&b.allowInternal, true}, "allow-internal", "internal `host` or host:port that the pages may use; repeat or separate with commas")
	if fs.Name() != "remediate" { // where it is about pages
		fs.IntVar(&b.concurrency, "concurrency", 2, "`number` of browsers at the same time")
	}
}

// engine warns about the sandbox on standard error.
func (a *app) engine(b browserFlags) (service.Engine, error) {
	if b.concurrency < 1 || b.concurrency > 16 {
		return nil, usagef("--concurrency must be between 1 and 16")
	}
	if b.noSandbox {
		a.fail("no_sandbox", "warning: Chromium runs without its sandbox. A malicious page could take over this user account.", "")
	}
	return a.newEngine(engine.Config{ChromePath: b.chrome, NoSandbox: b.noSandbox, Concurrency: b.concurrency, Version: a.versionText()}), nil
}
