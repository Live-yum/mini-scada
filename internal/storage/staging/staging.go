// Package staging owns the importer's staging filesystem boundary: the data
// directory layout, the identifier shape used for generated names and the paths
// for staged scenes, staged assets and retained import originals.
//
// The rules are the same ones internal/importer used before this package was
// split out: dataDir defaults to "data", every managed directory must be a real
// directory (never a symlink), staging identifiers are 32 lowercase hex
// characters, and one staged scene lives at <root>/<batch>-<screen>.json.
// Keeping them here makes path construction a storage concern and leaves the
// importer to decide only when a staged file is written, read or removed.
package staging

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
)

// idPattern is the canonical staging identifier: the 32 lowercase hex
// characters produced for batch, file, screen and candidate IDs. Every staged
// path is derived from identifiers that match it, so a caller cannot smuggle a
// path separator or ".." into a staging path.
var idPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ValidID reports whether id has the staging identifier shape used by batches,
// files, screens and candidates. Callers use it to reject malformed route
// parameters before they reach SQL or the filesystem.
func ValidID(id string) bool {
	return idPattern.MatchString(id)
}

// Root returns the import staging root <dataDir>/staging/imports. It creates
// dataDir, <dataDir>/staging and <dataDir>/staging/imports when missing
// (0700), then re-checks each one with Lstat: an existing path that is not a
// real directory (a file, or a symlink pointing elsewhere) is rejected instead
// of being followed.
func Root(dataDir string) (string, error) {
	if dataDir == "" {
		dataDir = "data"
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return "", err
	}
	for _, p := range []string{dataDir, filepath.Join(dataDir, "staging"), filepath.Join(dataDir, "staging", "imports")} {
		if err := os.Mkdir(p, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
		i, err := os.Lstat(p)
		if err != nil || !i.IsDir() || i.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("invalid staging directory")
		}
	}
	return filepath.Join(dataDir, "staging", "imports"), nil
}

// Path returns the staged scene file for one batch and screen. Both IDs must
// have the staging identifier shape; the generated name is flat, so traversal
// separators are rejected before the path is joined.
func Path(root, batch, screen string) (string, error) {
	if !ValidID(batch) || !ValidID(screen) {
		return "", errors.New("invalid staging identifier")
	}
	return filepath.Join(root, batch+"-"+screen+".json"), nil
}

// AssetRoot returns the staged image asset directory <dataDir>/assets. It is a
// pure path helper: the assets package owns creating and validating it.
func AssetRoot(dataDir string) string {
	if dataDir == "" {
		dataDir = "data"
	}
	return filepath.Join(dataDir, "assets")
}

// OriginalRoot returns the immutable import-original directory
// <dataDir>/import-originals. Files are kept per batch so operators can
// re-check exactly what was uploaded. Like Root, it creates the directory
// (0700) and rejects a non-directory or symlink at that path.
func OriginalRoot(dataDir string) (string, error) {
	if dataDir == "" {
		dataDir = "data"
	}
	dir := filepath.Join(dataDir, "import-originals")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("invalid import original directory")
	}
	return dir, nil
}
