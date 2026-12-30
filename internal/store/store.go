// Package store keeps the history of comparisons: a SQLite database and a
// directory of artifacts for each one. It never sees credentials.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/cbspire/piper/internal/model"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Status of a comparison.
type Status string

const (
	Queued    Status = "queued"
	Running   Status = "running"
	Done      Status = "done"
	Failed    Status = "failed"
	Cancelled Status = "cancelled"
)

// Finished tells whether the status is final.
func (s Status) Finished() bool { return s == Done || s == Failed || s == Cancelled }

// Record is one comparison in the history.
type Record struct {
	ID         string         `json:"id"`
	Group      string         `json:"group"`
	Project    string         `json:"project,omitempty"`
	Reference  string         `json:"reference"`
	Target     string         `json:"target"`
	Viewport   model.Viewport `json:"viewport"`
	Status     Status         `json:"status"`
	Stage      string         `json:"stage"`
	Error      string         `json:"error,omitempty"`
	CreatedAt  time.Time      `json:"createdAt"`
	FinishedAt *time.Time     `json:"finishedAt,omitempty"`
	Summary    *model.Summary `json:"summary,omitempty"`
}

// Project is a saved pair of URLs with its options.
type Project struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Reference string        `json:"reference"`
	Target    string        `json:"target"`
	Options   model.Options `json:"options"`
	CreatedAt time.Time     `json:"createdAt"`
}

var (
	ErrNotFound = errors.New("not found")
	// ErrNotReady is returned for the report of a comparison without one.
	ErrNotReady = errors.New("the comparison has no report")
	// ErrBusy is returned when deleting a comparison that is still running.
	ErrBusy = errors.New("the comparison is still running")
	// ErrVerifying is returned while the fixes of a comparison are tried.
	ErrVerifying = errors.New("the fixes of this comparison are being verified")
)

// Options of a Store. Zero limits are unlimited.
type Options struct {
	Dir              string
	MaxArtifactBytes int64         // a larger image is not kept
	MaxTotalBytes    int64         // the oldest comparisons are deleted above it
	MaxAge           time.Duration // older comparisons are deleted
}

// Store is safe for concurrent use, also by several processes.
type Store struct {
	db    *sql.DB
	opts  Options
	owner string
	now   func() time.Time
}

// DefaultDir is PIPER_DATA, or a directory in the user's configuration.
func DefaultDir() (string, error) {
	if d := os.Getenv("PIPER_DATA"); d != "" {
		return filepath.Abs(d)
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("no place for the data, set PIPER_DATA: %w", err)
	}
	return filepath.Join(base, "piper"), nil
}

var idRE = regexp.MustCompile(`^[a-z0-9]{8,64}$`)

// ValidID tells whether a string can be an identifier. Nothing else ever
// becomes part of a path.
func ValidID(id string) bool { return idRE.MatchString(id) }

// NewID returns a random identifier.
func NewID() string {
	var b [16]byte
	rand.Read(b[:])
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b[:]))
}

// Open creates or opens the data directory, updates the schema and marks what
// a dead process left running as failed.
func Open(ctx context.Context, o Options) (*Store, error) {
	if o.Dir == "" {
		return nil, errors.New("no data directory")
	}
	for _, d := range []string{o.Dir, filepath.Join(o.Dir, "comparisons")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
		if err := os.Chmod(d, 0o700); err != nil { // it may have existed with other permissions
			return nil, err
		}
	}
	path := filepath.Join(o.Dir, "piper.db")
	// SQLite gives the journal files the permissions of the database.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	if err := os.Chmod(path, 0o600); err != nil {
		return nil, err
	}
	slashed := filepath.ToSlash(path)
	if !strings.HasPrefix(slashed, "/") { // C:/...
		slashed = "/" + slashed
	}
	dsn := url.URL{Scheme: "file", Path: slashed, RawQuery: "_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_txlock=immediate"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // short statements only: simpler than handling busy errors
	s := &Store{db: db, opts: o, owner: NewID(), now: time.Now}
	// Switching a new database to WAL does not honour the busy timeout, so two
	// processes that start together have to try again.
	for try := 0; ; try++ {
		if err = s.migrate(ctx); err == nil || try == 100 || !strings.Contains(err.Error(), "SQLITE_BUSY") {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(50 * time.Millisecond):
		}
	}
	if err == nil {
		err = s.recoverStale(ctx)
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("database %s: %w", path, err)
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Dir is the data directory.
func (s *Store) Dir() string { return s.opts.Dir }

func (s *Store) migrate(ctx context.Context) error {
	files, err := fs.Glob(migrations, "migrations/*.sql") // sorted
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil) // immediate: two processes cannot migrate together
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > len(files) {
		return fmt.Errorf("made by a newer Piper (schema %d, this one knows %d)", version, len(files))
	}
	for i := version; i < len(files); i++ {
		b, err := migrations.ReadFile(files[i])
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(b)); err != nil {
			return fmt.Errorf("%s: %w", files[i], err)
		}
	}
	if version < len(files) {
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", len(files))); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// recoverStale fails the unfinished comparisons whose process is gone. Several
// processes can share the directory, so one that is alive keeps its own.
func (s *Store) recoverStale(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, "SELECT DISTINCT owner, owner_pid FROM comparisons WHERE status IN ('queued', 'running') OR stage <> ''")
	if err != nil {
		return err
	}
	var gone []string
	for rows.Next() {
		var owner string
		var pid int
		if err := rows.Scan(&owner, &pid); err != nil {
			rows.Close()
			return err
		}
		// Our own pid with another owner is a pid used again, as in containers.
		if pid == os.Getpid() || !alive(pid) {
			gone = append(gone, owner)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, owner := range gone {
		if _, err := s.db.ExecContext(ctx, `UPDATE comparisons SET status = 'failed', stage = '', finished_at = ?,
			error = 'Piper stopped before the comparison finished' WHERE owner = ? AND status IN ('queued', 'running')`,
			s.now().UnixMilli(), owner); err != nil {
			return err
		}
		// The report is still there: only the verification is lost.
		if _, err := s.db.ExecContext(ctx, `UPDATE comparisons SET stage = '', error = 'Piper stopped before the verification finished'
			WHERE owner = ? AND status = 'done' AND stage <> ''`, owner); err != nil {
			return err
		}
	}
	return nil
}

func alive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	defer p.Release()
	if runtime.GOOS == "windows" {
		return true // FindProcess fails there when it does not exist
	}
	err = p.Signal(syscall.Signal(0))
	return err == nil || errors.Is(err, os.ErrPermission)
}

// Create adds a comparison. ID, Group, Status and CreatedAt are filled when empty.
func (s *Store) Create(ctx context.Context, r *Record) error {
	if r.ID == "" {
		r.ID = NewID()
	}
	if r.Group == "" {
		r.Group = r.ID
	}
	if !ValidID(r.ID) || !ValidID(r.Group) {
		return errors.New("invalid id")
	}
	if r.Status == "" {
		r.Status = Queued
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = s.now()
	}
	r.CreatedAt = r.CreatedAt.UTC().Truncate(time.Millisecond)
	vp, err := json.Marshal(r.Viewport)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO comparisons (id, grp, project, reference, target, viewport, status, stage, created_at, owner_pid, owner)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.Group, r.Project, r.Reference, r.Target, string(vp), r.Status, r.Stage, r.CreatedAt.UnixMilli(), os.Getpid(), s.owner)
	return err
}

// Progress updates the stage of an unfinished comparison.
func (s *Store) Progress(ctx context.Context, id string, status Status, stage string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE comparisons SET status = ?, stage = ? WHERE id = ? AND status IN ('queued', 'running')", status, stage, id)
	return err
}

// Finish ends a comparison without a report. It does nothing when the
// comparison already ended.
func (s *Store) Finish(ctx context.Context, id string, status Status, message string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE comparisons SET status = ?, stage = '', error = ?, finished_at = ? WHERE id = ? AND status IN ('queued', 'running')",
		status, message, s.now().UnixMilli(), id)
	return err
}

// BeginVerification takes a finished comparison for the time its fixes are
// tried. Its status stays done, with the stage "verifying": the report can still
// be read. EndVerification must follow.
func (s *Store) BeginVerification(ctx context.Context, id string) error {
	if err := s.done(ctx, id); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, "UPDATE comparisons SET stage = 'verifying', error = '', owner_pid = ?, owner = ? WHERE id = ? AND status = 'done' AND stage = ''",
		os.Getpid(), s.owner, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrVerifying
	}
	return nil
}

// EndVerification releases a comparison. message is empty when it worked.
func (s *Store) EndVerification(ctx context.Context, id, message string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE comparisons SET stage = '', error = ? WHERE id = ? AND status = 'done'", message, id)
	return err
}

const columns = "id, grp, project, reference, target, viewport, status, stage, error, created_at, finished_at, summary"

func scanRecord(row interface{ Scan(...any) error }) (*Record, error) {
	var r Record
	var vp string
	var created int64
	var finished sql.NullInt64
	var summary sql.NullString
	err := row.Scan(&r.ID, &r.Group, &r.Project, &r.Reference, &r.Target, &vp, &r.Status, &r.Stage, &r.Error, &created, &finished, &summary)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(vp), &r.Viewport); err != nil {
		return nil, err
	}
	r.CreatedAt = time.UnixMilli(created).UTC()
	if finished.Valid {
		t := time.UnixMilli(finished.Int64).UTC()
		r.FinishedAt = &t
	}
	if summary.Valid {
		r.Summary = new(model.Summary)
		if err := json.Unmarshal([]byte(summary.String), r.Summary); err != nil {
			return nil, err
		}
	}
	return &r, nil
}

// Get returns one comparison.
func (s *Store) Get(ctx context.Context, id string) (*Record, error) {
	if !ValidID(id) {
		return nil, ErrNotFound
	}
	return scanRecord(s.db.QueryRowContext(ctx, "SELECT "+columns+" FROM comparisons WHERE id = ?", id))
}

// List returns the newest comparisons, of one project when it is not empty.
func (s *Store) List(ctx context.Context, limit int, project string) ([]Record, error) {
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+columns+" FROM comparisons WHERE ? = '' OR project = ? ORDER BY created_at DESC, rowid DESC LIMIT ?", project, project, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Record{}
	for rows.Next() {
		r, err := scanRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// SaveProject adds a project. ID and CreatedAt are filled.
func (s *Store) SaveProject(ctx context.Context, p *Project) error {
	p.ID, p.CreatedAt = NewID(), s.now().UTC().Truncate(time.Millisecond)
	p.Options.Reference, p.Options.Target = model.Credentials{}, model.Credentials{}
	opts, err := json.Marshal(p.Options)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "INSERT INTO projects (id, name, reference, target, options, created_at) VALUES (?, ?, ?, ?, ?, ?)",
		p.ID, p.Name, p.Reference, p.Target, string(opts), p.CreatedAt.UnixMilli())
	return err
}

// Projects lists the projects by name.
func (s *Store) Projects(ctx context.Context) ([]Project, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, name, reference, target, options, created_at FROM projects ORDER BY name COLLATE NOCASE, created_at")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Project{}
	for rows.Next() {
		var p Project
		var opts string
		var created int64
		if err := rows.Scan(&p.ID, &p.Name, &p.Reference, &p.Target, &opts, &created); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(opts), &p.Options); err != nil {
			return nil, err
		}
		p.CreatedAt = time.UnixMilli(created).UTC()
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeleteProject removes a project and keeps its comparisons.
func (s *Store) DeleteProject(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM projects WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_, err = s.db.ExecContext(ctx, "UPDATE comparisons SET project = '' WHERE project = ?", id)
	return err
}
