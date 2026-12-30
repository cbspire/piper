package store

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/cbspire/piper/internal/model"
)

var ctx = context.Background()

func open(t *testing.T, o Options) *Store {
	t.Helper()
	if o.Dir == "" {
		name := "data dir?#" // what a database URL would misread
		if runtime.GOOS == "windows" {
			name = "data dir#" // no question marks in file names
		}
		o.Dir = filepath.Join(t.TempDir(), name)
	}
	s, err := Open(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func add(t *testing.T, s *Store, done bool) *Record {
	t.Helper()
	r := &Record{Reference: "https://reference.example", Target: "https://target.example", Viewport: model.Mobile}
	if err := s.Create(ctx, r); err != nil {
		t.Fatal(err)
	}
	if done {
		if err := s.Save(ctx, &model.Report{ID: r.ID, Summary: model.Summary{Findings: 2}}, map[string]image.Image{
			model.ArtifactReference: image.NewNRGBA(image.Rect(0, 0, 50, 50)),
		}); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func TestLifecycle(t *testing.T) {
	s := open(t, Options{})
	a, b := add(t, s, false), add(t, s, false)
	if _, err := s.Report(ctx, a.ID); !errors.Is(err, ErrNotReady) {
		t.Errorf("report while running: %v", err)
	}
	if err := s.Delete(ctx, a.ID); !errors.Is(err, ErrBusy) {
		t.Errorf("delete while running: %v", err)
	}
	if err := s.Progress(ctx, a.ID, Running, "comparing"); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.Get(ctx, a.ID); r.Status != Running || r.Stage != "comparing" || r.Viewport != model.Mobile || r.Group != a.ID {
		t.Errorf("record: %+v", r)
	}
	rep := &model.Report{ID: a.ID, Summary: model.Summary{Findings: 3}}
	img := map[string]image.Image{model.ArtifactDiff: image.NewNRGBA(image.Rect(0, 0, 4, 3))}
	if err := s.Save(ctx, rep, img); err != nil {
		t.Fatal(err)
	}
	r, _ := s.Get(ctx, a.ID)
	if r.Status != Done || r.Summary == nil || r.Summary.Findings != 3 || r.FinishedAt == nil {
		t.Errorf("done: %+v", r)
	}
	if got, err := s.Image(ctx, a.ID, model.ArtifactDiff); err != nil || got.Bounds().Dx() != 4 {
		t.Errorf("image: %v", err)
	}
	if _, err := s.Artifact(ctx, a.ID, model.ArtifactMask); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing artifact: %v", err)
	}
	rep.Summary.Findings = 9
	if err := s.UpdateReport(ctx, rep); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Report(ctx, a.ID); got.Summary.Findings != 9 {
		t.Error("report not updated")
	}

	if err := s.Finish(ctx, b.ID, Cancelled, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(ctx, &model.Report{ID: b.ID}, nil); err == nil {
		t.Error("a cancelled comparison came back")
	}
	if l, _ := s.List(ctx, 1, ""); len(l) != 1 || l[0].ID != b.ID {
		t.Errorf("list: %+v", l)
	}
	if err := s.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.dir(a.ID)); !os.IsNotExist(err) {
		t.Error("files left")
	}
	if _, err := s.Get(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted: %v", err)
	}
}

func TestPathTraversal(t *testing.T) {
	s := open(t, Options{})
	r := add(t, s, true)
	secret := filepath.Join(s.Dir(), "secret.png")
	os.WriteFile(secret, []byte("x"), 0o600)
	for _, id := range []string{"..", "../..", "", ".", r.ID + "/..", "%2e%2e", strings.Repeat("a", 65), strings.ToUpper(r.ID)} {
		if _, err := s.Artifact(ctx, id, model.ArtifactReference); !errors.Is(err, ErrNotFound) {
			t.Errorf("artifact of %q: %v", id, err)
		}
		if err := s.Delete(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("delete %q: %v", id, err)
		}
	}
	for _, name := range []string{"../../secret.png", "report.json", "", "reference.png/", "../" + r.ID + "/reference.png"} {
		if _, err := s.Artifact(ctx, r.ID, name); !errors.Is(err, ErrNotFound) {
			t.Errorf("name %q: %v", name, err)
		}
	}
	if err := s.Create(ctx, &Record{ID: "../../x"}); err == nil {
		t.Error("invalid id accepted")
	}
	other := add(t, s, false)
	if err := s.Save(ctx, &model.Report{ID: other.ID}, map[string]image.Image{"../x.png": image.NewGray(image.Rect(0, 0, 1, 1))}); err == nil {
		t.Error("invalid artifact accepted")
	}
}

func TestPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	s := open(t, Options{})
	add(t, s, true)
	filepath.Walk(s.Dir(), func(p string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s is %v", p, fi.Mode())
		}
		return err
	})
}

func TestStaleComparisonsFail(t *testing.T) {
	s := open(t, Options{})
	mine, foreign := add(t, s, false), add(t, s, false)
	// The parent of the test is alive and is not us.
	if _, err := s.db.Exec("UPDATE comparisons SET owner_pid = ?, owner = 'other' WHERE id = ?", os.Getppid(), foreign.ID); err != nil {
		t.Fatal(err)
	}
	s2 := open(t, Options{Dir: s.Dir()})
	if r, _ := s2.Get(ctx, mine.ID); r.Status != Failed || r.Error == "" {
		t.Errorf("left behind: %+v", r)
	}
	if r, _ := s2.Get(ctx, foreign.ID); r.Status != Queued {
		t.Errorf("of a live process: %+v", r)
	}
}

func TestMigrations(t *testing.T) {
	s := open(t, Options{})
	r := add(t, s, true)
	s.Close()
	s = open(t, Options{Dir: s.Dir()}) // nothing to do the second time
	if _, err := s.Get(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	var mode string
	if s.db.QueryRow("PRAGMA journal_mode").Scan(&mode); mode != "wal" {
		t.Errorf("journal: %s", mode)
	}
	if _, err := s.db.Exec("PRAGMA user_version = 99"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := Open(ctx, Options{Dir: s.Dir()}); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Errorf("newer schema: %v", err)
	}
}

func TestRetention(t *testing.T) {
	s := open(t, Options{})
	a, b := add(t, s, true), add(t, s, true)
	running := add(t, s, false)
	var size int64
	s.db.QueryRow("SELECT size FROM comparisons WHERE id = ?", a.ID).Scan(&size)
	if size == 0 {
		t.Fatal("no size")
	}
	s.opts.MaxTotalBytes = size * 2
	c := add(t, s, true)
	if _, err := s.Get(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Error("the oldest one is still there")
	}
	if _, err := s.Get(ctx, b.ID); err != nil {
		t.Error("deleted too much")
	}
	s.opts.MaxAge = time.Hour
	s.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if err := s.Prune(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.List(ctx, 0, ""); len(l) != 2 { // the kept one and the running one
		t.Errorf("%d left", len(l))
	}
	if _, err := s.Get(ctx, running.ID); err != nil {
		t.Error("a running comparison was deleted")
	}
}

func TestArtifactLimit(t *testing.T) {
	s := open(t, Options{MaxArtifactBytes: 60})
	r := add(t, s, false)
	rep := &model.Report{ID: r.ID}
	if err := s.Save(ctx, rep, map[string]image.Image{
		model.ArtifactTarget: image.NewNRGBA(image.Rect(0, 0, 900, 900)),
	}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Report(ctx, r.ID)
	if len(got.Warnings) != 1 {
		t.Errorf("warnings: %v", got.Warnings)
	}
	if _, err := s.Artifact(ctx, r.ID, model.ArtifactTarget); !errors.Is(err, ErrNotFound) {
		t.Errorf("artifact: %v", err)
	}
}

func TestProjects(t *testing.T) {
	s := open(t, Options{})
	p := &Project{Name: "Shop", Reference: "https://reference.example", Target: "https://target.example", Options: model.DefaultOptions()}
	p.Options.Reference.Headers = map[string]string{"Authorization": "topsecret"}
	if err := s.SaveProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	r := &Record{Project: p.ID}
	s.Create(ctx, r)
	add(t, s, false)
	if l, _ := s.List(ctx, 0, p.ID); len(l) != 1 {
		t.Errorf("by project: %d", len(l))
	}
	l, err := s.Projects(ctx)
	if err != nil || len(l) != 1 || l[0].Options.Threshold != 0.1 {
		t.Errorf("projects: %+v %v", l, err)
	}
	s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	if b, _ := os.ReadFile(filepath.Join(s.Dir(), "piper.db")); strings.Contains(string(b), "topsecret") {
		t.Error("credentials stored")
	}
	if err := s.DeleteProject(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteProject(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("twice: %v", err)
	}
	if got, _ := s.Get(ctx, r.ID); got == nil || got.Project != "" {
		t.Errorf("comparison of a deleted project: %+v", got)
	}
}

func TestVerification(t *testing.T) {
	s := open(t, Options{})
	if err := s.BeginVerification(ctx, add(t, s, false).ID); !errors.Is(err, ErrNotReady) {
		t.Errorf("without a report: %v", err)
	}
	r := add(t, s, true)
	if err := s.BeginVerification(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginVerification(ctx, r.ID); !errors.Is(err, ErrVerifying) {
		t.Errorf("twice: %v", err)
	}
	if err := s.Delete(ctx, r.ID); !errors.Is(err, ErrVerifying) {
		t.Errorf("deleted meanwhile: %v", err)
	}
	if got, _ := s.Get(ctx, r.ID); got.Status != Done || got.Stage != "verifying" {
		t.Errorf("record: %+v", got)
	}
	if err := s.EndVerification(ctx, r.ID, "no browser"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx, r.ID); got.Status != Done || got.Stage != "" || got.Error != "no browser" {
		t.Errorf("record after: %+v", got)
	}

	// A process that died while verifying leaves a comparison that can be used.
	if err := s.BeginVerification(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	s2 := open(t, Options{Dir: s.Dir()})
	if got, _ := s2.Get(ctx, r.ID); got.Status != Done || got.Stage != "" {
		t.Errorf("left behind: %+v", got)
	}
	if _, err := s2.Report(ctx, r.ID); err != nil {
		t.Error(err)
	}
}

func TestOpenTogether(t *testing.T) {
	for range 10 {
		dir := t.TempDir()
		start := make(chan struct{})
		errs := make(chan error, 8)
		for range cap(errs) {
			go func() {
				<-start
				s, err := Open(context.Background(), Options{Dir: dir})
				if err == nil {
					err = s.Close()
				}
				errs <- err
			}()
		}
		close(start)
		for range cap(errs) {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
	}
}
