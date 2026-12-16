package mgp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
)

// ConvertWorkerContext uses compact private file output only for large, flat
// editable rectangle pages. All other HT models retain the byte-returning
// ConvertContext form. The worker owns and cleans its private directory.
func ConvertWorkerContext(ctx context.Context, data []byte, mode string, maxHTBytes int64, openHT func(string) (io.WriteCloser, error)) (*Result, error) {
	if openHT == nil || maxHTBytes <= 0 {
		return nil, errors.New("MGP worker HT 输出不可用")
	}
	return convertWithHTSerializer(ctx, DefaultStages(), data, mode, workerHTSerializer(ctx, mode, maxHTBytes, openHT))
}

func workerHTSerializer(ctx context.Context, mode string, maxHTBytes int64, openHT func(string) (io.WriteCloser, error)) htSerializer {
	return func(name string, model any) ([]byte, ManifestFile, error) {
		eligible := mode == ModeEditable && name == "editable.ht.json" && isLargePlainRectangleHT(ctx, model)
		if err := ctx.Err(); err != nil {
			return nil, ManifestFile{}, err
		}
		if !eligible {
			return serializeHTBytes(name, model)
		}
		file, err := writeWorkerHT(ctx, name, model, maxHTBytes, openHT)
		return nil, file, err
	}
}

func writeWorkerHT(ctx context.Context, name string, model any, maxBytes int64, openHT func(string) (io.WriteCloser, error)) (ManifestFile, error) {
	if err := ctx.Err(); err != nil {
		return ManifestFile{}, err
	}
	dst, err := openHT(name)
	if err != nil {
		return ManifestFile{}, err
	}
	if dst == nil {
		return ManifestFile{}, errors.New("MGP worker HT 输出不可用")
	}
	w := workerHTWriter{ctx: ctx, dst: dst, limit: maxBytes, digest: sha256.New()}
	// Private HT transfer files do not need indentation. Keep the same JSON
	// values and escaping as ordinary conversion, without the indent buffer.
	encoder := json.NewEncoder(&w)
	encoder.SetEscapeHTML(false)
	err = encoder.Encode(model)
	if err == nil {
		err = w.finish()
	}
	closeErr := dst.Close()
	if err != nil {
		return ManifestFile{}, err
	}
	if closeErr != nil {
		return ManifestFile{}, closeErr
	}
	if err := ctx.Err(); err != nil {
		return ManifestFile{}, err
	}
	return ManifestFile{
		Name: name, MIME: "application/json", SHA256: hex.EncodeToString(w.digest.Sum(nil)), Size: w.size,
	}, nil
}

// workerHTWriter holds just the final byte so it can omit the Encoder's
// terminating LF, even if the Encoder writes multiple chunks. The Encoder
// still prepares its own encoded value; this avoids a second full buffer.
type workerHTWriter struct {
	ctx     context.Context
	dst     io.Writer
	digest  hash.Hash
	limit   int64
	size    int64
	last    byte
	hasLast bool
}

func (w *workerHTWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}
	writeLen := len(p) - 1
	if w.hasLast {
		writeLen++
	}
	if int64(writeLen) > w.limit-w.size {
		return 0, errors.New("MGP worker HT 输出文件过大")
	}
	if w.hasLast {
		last := [...]byte{w.last}
		if _, err := w.writeBytes(last[:]); err != nil {
			return 0, err
		}
	}
	if n, err := w.writeBytes(p[:len(p)-1]); err != nil {
		return n, err
	}
	w.last, w.hasLast = p[len(p)-1], true
	return len(p), nil
}

func (w *workerHTWriter) writeBytes(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	n, err := w.dst.Write(p)
	if n < 0 || n > len(p) {
		return 0, io.ErrShortWrite
	}
	w.size += int64(n)
	_, _ = w.digest.Write(p[:n])
	if err == nil && n != len(p) {
		return n, io.ErrShortWrite
	}
	return n, err
}

func (w *workerHTWriter) finish() error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	if !w.hasLast || w.last != '\n' {
		return errors.New("MGP worker HT JSON 终止符无效")
	}
	return nil
}
