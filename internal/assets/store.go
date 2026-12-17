package assets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

const MaxImageBytes = 50 << 20
const MaxImagePixels = 40000000

var digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Image is validated image metadata. Key is derived solely from Hash.
type Image struct {
	Hash   string `json:"hash"`
	MIME   string `json:"mime"`
	Size   int64  `json:"size"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Key    string `json:"-"`
}

func ValidateImage(data []byte) (Image, error) {
	var out Image
	if len(data) == 0 || len(data) > MaxImageBytes {
		return out, errors.New("image size exceeds limit")
	}
	cfg, kind, e := image.DecodeConfig(bytes.NewReader(data))
	if e != nil {
		return out, errors.New("invalid image header")
	}
	if kind != "png" && kind != "jpeg" {
		return out, errors.New("unsupported image type")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > MaxImagePixels {
		return out, errors.New("image pixel limit exceeded")
	}
	// Decode the complete image so malformed compressed data and PNG CRC errors
	// cannot be accepted solely because their dimensions were plausible.
	decoded, actual, e := image.Decode(bytes.NewReader(data))
	if e != nil || actual != kind {
		return out, errors.New("invalid image contents")
	}
	if decoded.Bounds().Dx() != cfg.Width || decoded.Bounds().Dy() != cfg.Height {
		return out, errors.New("image dimensions changed during decoding")
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	mime := "image/png"
	if kind == "jpeg" {
		mime = "image/jpeg"
	}
	return Image{Hash: hash, MIME: mime, Size: int64(len(data)), Width: cfg.Width, Height: cfg.Height, Key: hash[:2] + "/" + hash}, nil
}

// StoreImage validates and atomically puts an immutable content-addressed file
// under root. Call RegisterImage in the same transaction as the version update.
// A failed database transaction leaves only an unreferenced file for later GC.
func StoreImage(root string, data []byte) (Image, error) {
	meta, e := ValidateImage(data)
	if e != nil {
		return Image{}, e
	}
	if e = os.MkdirAll(root, 0700); e != nil {
		return Image{}, e
	}
	rootInfo, e := os.Lstat(root)
	if e != nil || !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return Image{}, errors.New("invalid asset root")
	}
	dir := filepath.Join(root, meta.Hash[:2])
	if e = os.Mkdir(dir, 0700); e != nil && !os.IsExist(e) {
		return Image{}, e
	}
	info, e := os.Lstat(dir)
	if e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return Image{}, errors.New("invalid asset directory")
	}
	target := filepath.Join(dir, meta.Hash)
	if _, e = os.Lstat(target); e == nil {
		if e = verifyExisting(target, meta); e != nil {
			return Image{}, e
		}
		return meta, nil
	} else if !os.IsNotExist(e) {
		return Image{}, e
	}
	file, e := os.CreateTemp(dir, ".pending-*")
	if e != nil {
		return Image{}, e
	}
	tmp := file.Name()
	defer os.Remove(tmp)
	if e = file.Chmod(0600); e == nil {
		_, e = file.Write(data)
	}
	if e == nil {
		e = file.Sync()
	}
	closeErr := file.Close()
	if e != nil {
		return Image{}, e
	}
	if closeErr != nil {
		return Image{}, closeErr
	}
	// A hard link is an atomic no-replace publication on supported filesystems.
	// Never fall back to an overwriting rename if a concurrent writer wins.
	if e = os.Link(tmp, target); e != nil {
		if verifyExisting(target, meta) != nil {
			return Image{}, fmt.Errorf("publish asset: %w", e)
		}
	}
	return meta, nil
}

func verifyExisting(path string, meta Image) error {
	info, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if !info.Mode().IsRegular() || info.Size() != meta.Size {
		return errors.New("existing asset is not the expected regular file")
	}
	file, e := os.Open(path)
	if e != nil {
		return e
	}
	defer file.Close()
	h := sha256.New()
	if _, e = io.Copy(h, io.LimitReader(file, MaxImageBytes+1)); e != nil {
		return e
	}
	if hex.EncodeToString(h.Sum(nil)) != meta.Hash {
		return errors.New("existing asset digest mismatch")
	}
	return nil
}

// LoadImage derives the location from a validated digest and verifies file
// content again before any caller serves it or commits a scene reference.
func LoadImage(root, hash string) ([]byte, Image, error) {
	return LoadImageBounded(root, hash, MaxImageBytes)
}

// LoadImageBounded verifies the same content-addressed asset with a stricter
// byte limit before opening it and while reading it.
func LoadImageBounded(root, hash string, limit int64) ([]byte, Image, error) {
	if limit <= 0 || limit > MaxImageBytes {
		return nil, Image{}, errors.New("invalid asset read limit")
	}
	if !digestPattern.MatchString(hash) {
		return nil, Image{}, errors.New("invalid asset hash")
	}
	info, e := os.Lstat(root)
	if e != nil {
		return nil, Image{}, e
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, Image{}, errors.New("invalid asset root")
	}
	dir := filepath.Join(root, hash[:2])
	info, e = os.Lstat(dir)
	if e != nil {
		return nil, Image{}, e
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, Image{}, errors.New("invalid asset directory")
	}
	path := filepath.Join(dir, hash)
	info, e = os.Lstat(path)
	if e != nil {
		return nil, Image{}, e
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
		return nil, Image{}, errors.New("invalid asset file")
	}
	file, e := os.Open(path)
	if e != nil {
		return nil, Image{}, e
	}
	defer file.Close()
	data, e := io.ReadAll(io.LimitReader(file, limit+1))
	if e != nil {
		return nil, Image{}, e
	}
	if int64(len(data)) > limit {
		return nil, Image{}, errors.New("asset exceeds read limit")
	}
	meta, e := ValidateImage(data)
	if e != nil {
		return nil, Image{}, e
	}
	if meta.Hash != hash {
		return nil, Image{}, errors.New("asset digest mismatch")
	}
	return data, meta, nil
}

// RegisterImage belongs in the caller's transaction that creates the immutable
// screen version. A foreign-key failure rolls back the asset reference.
func RegisterImage(ctx context.Context, tx *sql.Tx, meta Image, versionID, kind string, createdMS int64) error {
	if !digestPattern.MatchString(meta.Hash) || meta.Key != meta.Hash[:2]+"/"+meta.Hash || (meta.MIME != "image/png" && meta.MIME != "image/jpeg") || meta.Size <= 0 || meta.Size > MaxImageBytes || (kind != "image" && kind != "preview") {
		return errors.New("invalid asset metadata")
	}
	_, e := tx.ExecContext(ctx, `INSERT INTO assets(sha256,mime,size_bytes,storage_key,created_ms) VALUES(?,?,?,?,?) ON CONFLICT(sha256) DO NOTHING`, meta.Hash, meta.MIME, meta.Size, meta.Key, createdMS)
	if e != nil {
		return e
	}
	var mime, key string
	var size int64
	if e = tx.QueryRowContext(ctx, `SELECT mime,size_bytes,storage_key FROM assets WHERE sha256=?`, meta.Hash).Scan(&mime, &size, &key); e != nil {
		return e
	}
	if mime != meta.MIME || size != meta.Size || key != meta.Key {
		return errors.New("conflicting asset metadata")
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO version_assets(version_id,asset_hash,kind) VALUES(?,?,?)`, versionID, meta.Hash, kind)
	return e
}
