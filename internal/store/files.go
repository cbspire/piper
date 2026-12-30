package store

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/cbspire/piper/internal/model"
)

const reportFile = "report.json"

// Artifacts lists the names Save accepts and Artifact serves.
var Artifacts = []string{
	model.ArtifactReference, model.ArtifactTarget, model.ArtifactDiff, model.ArtifactHeatmap, model.ArtifactMask,
}

func (s *Store) dir(id string) string { return filepath.Join(s.opts.Dir, "comparisons", id) }

var errTooLarge = errors.New("larger than the limit")

type limitedWriter struct {
	w    io.Writer
	left int64 // negative: no limit
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.left >= 0 {
		if int64(len(p)) > l.left {
			return 0, errTooLarge
		}
		l.left -= int64(len(p))
	}
	return l.w.Write(p)
}

// writeFile creates a private file and flushes it to disk.
func writeFile(path string, limit int64, write func(io.Writer) error) (err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, f.Close())
		if err != nil {
			os.Remove(path)
		}
	}()
	b := bufio.NewWriterSize(f, 1<<16)
	if err := write(&limitedWriter{b, limit}); err != nil {
		return err
	}
	if err := b.Flush(); err != nil {
		return err
	}
	return f.Sync()
}

// EncodePNG favours speed: screenshots are large and mostly flat.
func EncodePNG(w io.Writer, img image.Image) error {
	return (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(w, img)
}

// Save stores the report and its images, and marks the comparison as done. The
// files appear all together or not at all. An image over the size limit is left
// out with a warning in the report. Afterwards the retention limits apply.
func (s *Store) Save(ctx context.Context, rep *model.Report, images map[string]image.Image) (err error) {
	id := rep.ID
	if r, err := s.Get(ctx, id); err != nil {
		return err
	} else if r.Status.Finished() {
		return fmt.Errorf("the comparison is already %s", r.Status)
	}
	tmp, err := os.MkdirTemp(filepath.Join(s.opts.Dir, "comparisons"), ".tmp-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	limit := s.opts.MaxArtifactBytes
	if limit <= 0 {
		limit = -1
	}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	for name, img := range images {
		if !slices.Contains(Artifacts, name) {
			return fmt.Errorf("unknown artifact %q", name)
		}
		wg.Go(func() {
			err := writeFile(filepath.Join(tmp, name), limit, func(w io.Writer) error { return EncodePNG(w, img) })
			mu.Lock()
			defer mu.Unlock()
			switch {
			case errors.Is(err, errTooLarge):
				rep.Warnings = append(rep.Warnings, fmt.Sprintf("%s is larger than %d MB and was not kept.", name, limit>>20))
			case err != nil:
				errs = append(errs, err)
			}
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(tmp, reportFile), -1, func(w io.Writer) error { return json.NewEncoder(w).Encode(rep) }); err != nil {
		return err
	}
	size, err := dirSize(tmp)
	if err != nil {
		return err
	}
	summary, err := json.Marshal(rep.Summary)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.dir(id)); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE comparisons SET status = 'done', stage = '', finished_at = ?, summary = ?, size = ?
		WHERE id = ? AND status IN ('queued', 'running')`, s.now().UnixMilli(), string(summary), size, id)
	if err == nil {
		if n, _ := res.RowsAffected(); n == 0 {
			err = errors.New("the comparison was cancelled or deleted")
		}
	}
	if err != nil {
		os.RemoveAll(s.dir(id))
		return err
	}
	return s.Prune(ctx, id)
}

func dirSize(dir string) (int64, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	var n int64
	for _, e := range entries {
		if fi, err := e.Info(); err == nil {
			n += fi.Size()
		}
	}
	return n, nil
}

// WriteExport writes a file next to the comparison, so that it is deleted with
// it, and returns the path. Only a previous export can be replaced.
func (s *Store) WriteExport(ctx context.Context, id, ext string, write func(io.Writer) error) (string, error) {
	if !slices.Contains([]string{"json", "html", "md", "txt"}, ext) {
		return "", fmt.Errorf("unknown extension %q", ext)
	}
	if err := s.done(ctx, id); err != nil {
		return "", err
	}
	tmp := filepath.Join(s.dir(id), "."+NewID())
	if err := writeFile(tmp, -1, write); err != nil {
		return "", err
	}
	path := filepath.Join(s.dir(id), "export."+ext)
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return path, nil
}

// UpdateReport replaces a stored report, for example after a verification.
func (s *Store) UpdateReport(ctx context.Context, rep *model.Report) error {
	if err := s.done(ctx, rep.ID); err != nil {
		return err
	}
	tmp := filepath.Join(s.dir(rep.ID), "."+NewID())
	if err := writeFile(tmp, -1, func(w io.Writer) error { return json.NewEncoder(w).Encode(rep) }); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(s.dir(rep.ID), reportFile)); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func (s *Store) done(ctx context.Context, id string) error {
	r, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if r.Status != Done {
		return ErrNotReady
	}
	return nil
}

// Report reads the report of a finished comparison.
func (s *Store) Report(ctx context.Context, id string) (*model.Report, error) {
	if err := s.done(ctx, id); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(s.dir(id), reportFile))
	if err != nil {
		return nil, err
	}
	var rep model.Report
	if err := json.Unmarshal(b, &rep); err != nil {
		return nil, fmt.Errorf("stored report %s: %w", id, err)
	}
	return &rep, nil
}

// Artifact opens one image. Only the known names exist.
func (s *Store) Artifact(ctx context.Context, id, name string) (*os.File, error) {
	if !slices.Contains(Artifacts, name) {
		return nil, ErrNotFound
	}
	if err := s.done(ctx, id); err != nil {
		return nil, err
	}
	f, err := os.Open(filepath.Join(s.dir(id), name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	return f, err
}

// ArtifactBytes reads one image, for the exports that embed it.
func (s *Store) ArtifactBytes(ctx context.Context, id, name string) ([]byte, error) {
	f, err := s.Artifact(ctx, id, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// Image decodes one image.
func (s *Store) Image(ctx context.Context, id, name string) (image.Image, error) {
	f, err := s.Artifact(ctx, id, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return png.Decode(bufio.NewReader(f))
}

// Delete removes a finished comparison and its files.
func (s *Store) Delete(ctx context.Context, id string) error {
	r, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if !r.Status.Finished() {
		return ErrBusy
	}
	if r.Stage != "" {
		return ErrVerifying
	}
	// Files first: if this fails the record is still there to try again.
	if err := os.RemoveAll(s.dir(id)); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "DELETE FROM comparisons WHERE id = ?", id)
	return err
}

// Prune applies the retention limits to the finished comparisons, oldest
// first, and never deletes keep.
func (s *Store) Prune(ctx context.Context, keep string) error {
	if s.opts.MaxAge <= 0 && s.opts.MaxTotalBytes <= 0 {
		return nil
	}
	type item struct {
		id      string
		created int64
		size    int64
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id, created_at, size FROM comparisons WHERE status NOT IN ('queued', 'running') AND stage = '' ORDER BY created_at, rowid")
	if err != nil {
		return err
	}
	var items []item
	var total int64
	for rows.Next() {
		var i item
		if err := rows.Scan(&i.id, &i.created, &i.size); err != nil {
			rows.Close()
			return err
		}
		items = append(items, i)
		total += i.size
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	oldest := s.now().Add(-s.opts.MaxAge).UnixMilli()
	for _, i := range items {
		old := s.opts.MaxAge > 0 && i.created < oldest
		over := s.opts.MaxTotalBytes > 0 && total > s.opts.MaxTotalBytes
		if i.id == keep || !old && !over || !old && i.size == 0 {
			continue
		}
		if err := s.Delete(ctx, i.id); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		total -= i.size
	}
	// Leftovers of a crash in the middle of Save.
	tmps, _ := filepath.Glob(filepath.Join(s.opts.Dir, "comparisons", ".tmp-*"))
	for _, t := range tmps {
		if fi, err := os.Stat(t); err == nil && s.now().Sub(fi.ModTime()) > time.Hour {
			os.RemoveAll(t)
		}
	}
	return nil
}
