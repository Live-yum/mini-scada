// Package backup creates offline archives and restores only into a new directory.
// The operator must stop the application and IoTDB and obtain a consistent
// IoTDB snapshot independently; these files are not a distributed transaction.
package backup

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const maxEntries = 100000
const maxBytes int64 = 100 << 30

type Entry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}
type Manifest struct {
	Version          int       `json:"version"`
	CreatedAt        time.Time `json:"createdAt"`
	HasIoTDBSnapshot bool      `json:"hasIoTDBSnapshot"`
	Entries          []Entry   `json:"entries"`
}
type Options struct {
	Database, Assets, Originals, IoTDBSnapshot, Output string
	ConfirmStopped                                     bool
}

func within(dir, file string) bool {
	rel, e := filepath.Rel(dir, file)
	return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
func safePath(p string) bool {
	return p != "" && fs.ValidPath(p) && !strings.Contains(p, "\\") && !strings.Contains(p, ":") && filepath.IsLocal(filepath.FromSlash(p)) && (p == "config.db" || strings.HasPrefix(p, "assets/") || strings.HasPrefix(p, "import-originals/") || strings.HasPrefix(p, "iotdb/"))
}
func verifyFile(f string) error {
	info, e := os.Lstat(f)
	if e != nil {
		return e
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("not a regular file: %s", f)
	}
	return nil
}
func addFile(z *zip.Writer, name, source string, entries *[]Entry, total *int64) error {
	if !safePath(name) {
		return fmt.Errorf("unsafe archive name %q", name)
	}
	if len(*entries) >= maxEntries {
		return errors.New("too many files")
	}
	if e := verifyFile(source); e != nil {
		return e
	}
	f, e := os.Open(source)
	if e != nil {
		return e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil {
		return e
	}
	if info.Size() < 0 || info.Size() > maxBytes-*total {
		return errors.New("backup size limit exceeded")
	}
	w, e := z.Create(name)
	if e != nil {
		return e
	}
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(w, h), f)
	if e != nil {
		return e
	}
	if n != info.Size() {
		return errors.New("source changed during backup")
	}
	*total += n
	*entries = append(*entries, Entry{Path: name, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))})
	return nil
}
func addTree(z *zip.Writer, prefix, root string, entries *[]Entry, total *int64) error {
	if root == "" {
		return nil
	}
	info, e := os.Lstat(root)
	if e != nil {
		return e
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("not a real directory: %s", root)
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if p == root {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symbolic links are not allowed: %s", p)
		}
		if d.IsDir() {
			return nil
		}
		rel, e := filepath.Rel(root, p)
		if e != nil {
			return e
		}
		return addFile(z, prefix+"/"+filepath.ToSlash(rel), p, entries, total)
	})
}
func Create(ctx context.Context, o Options) error {
	if !o.ConfirmStopped {
		return errors.New("confirm that app and IoTDB are stopped")
	}
	dbPath, e := filepath.Abs(o.Database)
	if e != nil {
		return e
	}
	out, e := filepath.Abs(o.Output)
	if e != nil {
		return e
	}
	if e = verifyFile(dbPath); e != nil {
		return e
	}
	if o.Output == "" {
		return errors.New("output is required")
	}
	if _, e = os.Lstat(out); !errors.Is(e, os.ErrNotExist) {
		if e == nil {
			return errors.New("output already exists")
		}
		return e
	}
	for _, dir := range []string{o.Assets, o.Originals, o.IoTDBSnapshot} {
		if dir != "" {
			abs, e := filepath.Abs(dir)
			if e != nil {
				return e
			}
			if within(abs, out) {
				return errors.New("backup destination must be outside source directories")
			}
		}
	}
	tmpDir, e := os.MkdirTemp("", "mini-scada-backup-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(tmpDir)
	sqliteCopy := filepath.Join(tmpDir, "config.db")
	db, e := sql.Open("sqlite", dbPath)
	if e != nil {
		return e
	}
	_, e = db.ExecContext(ctx, "VACUUM INTO ?", sqliteCopy)
	closeErr := db.Close()
	if e != nil {
		return fmt.Errorf("sqlite snapshot: %w", e)
	}
	if closeErr != nil {
		return closeErr
	}
	tmp, e := os.CreateTemp(filepath.Dir(out), ".miniscada-*.zip")
	if e != nil {
		return e
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	z := zip.NewWriter(tmp)
	m := Manifest{Version: 1, CreatedAt: time.Now().UTC(), HasIoTDBSnapshot: o.IoTDBSnapshot != "", Entries: []Entry{}}
	var total int64
	if e = addFile(z, "config.db", sqliteCopy, &m.Entries, &total); e == nil {
		e = addTree(z, "assets", o.Assets, &m.Entries, &total)
	}
	if e == nil {
		e = addTree(z, "import-originals", o.Originals, &m.Entries, &total)
	}
	if e == nil {
		before := len(m.Entries)
		e = addTree(z, "iotdb", o.IoTDBSnapshot, &m.Entries, &total)
		if e == nil && o.IoTDBSnapshot != "" && len(m.Entries) == before {
			e = errors.New("IoTDB snapshot directory is empty")
		}
	}
	if e == nil {
		var w io.Writer
		w, e = z.Create("manifest.json")
		if e == nil {
			e = json.NewEncoder(w).Encode(m)
		}
	}
	ze := z.Close()
	ce := tmp.Close()
	if e != nil {
		return e
	}
	if ze != nil {
		return ze
	}
	if ce != nil {
		return ce
	}
	if _, e = os.Lstat(out); !errors.Is(e, os.ErrNotExist) {
		return errors.New("output already exists")
	}
	// A hard link is an atomic create-if-absent on the same volume; unlike
	// Rename it cannot replace a destination created concurrently.
	return os.Link(tmpName, out)
}

// Verify checks an archive end-to-end without leaving a restored directory.
// It reuses the same validation and temporary staging as Restore, then removes
// the staged copy; it does not prove that the target host will accept the data.
func Verify(ctx context.Context, archive string) (Manifest, error) {
	root, err := os.MkdirTemp("", "mini-scada-verify-")
	if err != nil {
		return Manifest{}, err
	}
	defer os.RemoveAll(root)
	return Restore(ctx, archive, filepath.Join(root, "restore"), true)
}

// Restore verifies the entire archive in a temporary sibling directory before
// copying it into a newly reserved destination. It never overwrites a file.
func Restore(ctx context.Context, archive, destination string, confirmStopped bool) (Manifest, error) {
	var m Manifest
	if !confirmStopped {
		return m, errors.New("confirm that app and IoTDB are stopped")
	}
	dst, e := filepath.Abs(destination)
	if e != nil {
		return m, e
	}
	if destination == "" {
		return m, errors.New("destination required")
	}
	if _, e = os.Lstat(dst); !errors.Is(e, os.ErrNotExist) {
		return m, errors.New("destination already exists")
	}
	r, e := zip.OpenReader(archive)
	if e != nil {
		return m, e
	}
	defer r.Close()
	if len(r.File) > maxEntries+1 {
		return m, errors.New("too many archive entries")
	}
	files := map[string]*zip.File{}
	names := map[string]bool{}
	for _, f := range r.File {
		name := f.Name
		norm := strings.ToLower(name)
		if names[norm] {
			return m, errors.New("duplicate archive path")
		}
		names[norm] = true
		if name != "manifest.json" && !safePath(name) {
			return m, fmt.Errorf("unsafe archive path: %s", name)
		}
		if !f.Mode().IsRegular() {
			return m, errors.New("non-regular archive entry")
		}
		files[name] = f
	}
	mf, ok := files["manifest.json"]
	if !ok || mf.UncompressedSize64 > 16<<20 {
		return m, errors.New("missing or oversized manifest")
	}
	rc, e := mf.Open()
	if e != nil {
		return m, e
	}
	e = json.NewDecoder(io.LimitReader(rc, 16<<20)).Decode(&m)
	rc.Close()
	if e != nil || m.Version != 1 || len(m.Entries) > maxEntries {
		return m, errors.New("invalid manifest")
	}
	if len(files) != len(m.Entries)+1 {
		return m, errors.New("manifest entry count mismatch")
	}
	stage, e := os.MkdirTemp(filepath.Dir(dst), ".miniscada-restore-")
	if e != nil {
		return m, e
	}
	defer os.RemoveAll(stage)
	seen := map[string]bool{}
	var total int64
	hasDB, hasIoTDB := false, false
	for _, entry := range m.Entries {
		if e = ctx.Err(); e != nil {
			return m, e
		}
		if !safePath(entry.Path) || seen[strings.ToLower(entry.Path)] {
			return m, errors.New("invalid manifest path")
		}
		seen[strings.ToLower(entry.Path)] = true
		f, ok := files[entry.Path]
		if !ok || entry.Size < 0 || uint64(entry.Size) != f.UncompressedSize64 || entry.Size > maxBytes-total {
			return m, errors.New("archive size or path mismatch")
		}
		total += entry.Size
		if entry.Path == "config.db" {
			hasDB = true
		}
		if strings.HasPrefix(entry.Path, "iotdb/") {
			hasIoTDB = true
		}
		target := filepath.Join(stage, filepath.FromSlash(path.Clean(entry.Path)))
		if !within(stage, target) {
			return m, errors.New("unsafe restore path")
		}
		if e = os.MkdirAll(filepath.Dir(target), 0700); e != nil {
			return m, e
		}
		out, e := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return m, e
		}
		in, e := f.Open()
		if e != nil {
			out.Close()
			return m, e
		}
		h := sha256.New()
		n, copyErr := io.Copy(io.MultiWriter(out, h), io.LimitReader(in, entry.Size+1))
		in.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return m, copyErr
		}
		if closeErr != nil {
			return m, closeErr
		}
		if n != entry.Size || hex.EncodeToString(h.Sum(nil)) != entry.SHA256 {
			return m, errors.New("archive checksum mismatch")
		}
	}
	if !hasDB || m.HasIoTDBSnapshot != hasIoTDB {
		return m, errors.New("incomplete backup")
	}
	if _, e = os.Lstat(dst); !errors.Is(e, os.ErrNotExist) {
		return m, errors.New("destination already exists")
	}
	if e = os.Mkdir(dst, 0700); e != nil {
		return m, e
	}
	// Reserve the destination exclusively, then link each verified file with
	// create-if-absent semantics. On failure the new destination is left for
	// inspection and is never silently removed.
	e = filepath.WalkDir(stage, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == stage {
			return nil
		}
		rel, err := filepath.Rel(stage, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.Mkdir(target, 0700)
		}
		return os.Link(p, target)
	})
	if e != nil {
		return m, fmt.Errorf("verified backup could not be fully placed in new directory %s: %w", dst, e)
	}
	return m, nil
}
