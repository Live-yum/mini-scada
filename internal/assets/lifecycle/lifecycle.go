// Package lifecycle provides the cross-process, crash-safe lock that serializes
// screen-asset lifecycle decisions between reference writers, the online
// garbage collector and scadactl assets.
//
// The defect this exists for: the collector re-reads the references to an
// unused-looking file and then deletes it. A concurrent save/import commit can
// register a screen-version reference in the window between that final check
// and the delete, leaving version_assets pointing at a file that no longer
// exists. Re-reading the database or comparing file ages cannot close that
// window: the check and the delete must be mutually exclusive with the
// commit's "verify file -> persist reference" sequence. The same is true for
// hash reuse, where an old hash is referenced again while the collector is
// about to remove it.
//
// The lock is a real OS file lock (LockFileEx on Windows, flock on Unix), not a
// sentinel file, so process death (crash, kill, power loss) makes the kernel
// release it: there is no stale-lock timeout and no permanent lock to clean up
// by hand. The lock file itself stays on disk between runs (deleting it would
// race another process); only the OS lock is released.
//
// # Lock protocol and ordering
//
// Every path that mutates the canonical asset directory or the references to it
// takes the same exclusive lock:
//
//   - writer (save/import/duplicate/restore/reference registration):
//     write the immutable file first (assets.StoreImageWithQuota holds the
//     quota .write.lock only for the quota check + file write), then Acquire,
//     then verify the file exists with the expected size/type/digest, then
//     persist the reference (version_assets and friends) in one short database
//     transaction while still holding the lock, then Release.
//   - online GC and scadactl assets: scan and prepare candidates outside the
//     lock, then Acquire, re-read every reference (version_assets plus active
//     staged scenes), re-stat the file, delete it, Release.
//
// The ordering is therefore: asset file write (.write.lock) -> lifecycle lock
// -> database transaction. Never acquire the lifecycle lock while holding an
// open database transaction (a GC waiting on a writer must never wait on
// SQLite), and never hold the lifecycle lock while acquiring the quota
// .write.lock (a file write always completes before the lifecycle lock is
// taken). GC and scadactl assets take only the lifecycle lock, never .write.lock, so
// there is no lock cycle.
//
// The lock is exclusive and not reentrant: a second Acquire in the same process
// (even from the goroutine that holds it) waits until Release. A caller that
// already holds the lock must not call Acquire/WithLock again.
package lifecycle

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// LockFileName is the lifecycle lock file inside the canonical asset root. It
// is dot-prefixed so the asset scanner, the quota accounting and scadactl
// assets all ignore it.
const LockFileName = ".lifecycle.lock"

// retryInterval is how often a blocked Acquire retries the non-blocking lock.
var retryInterval = 10 * time.Millisecond

// Lock is a held lifecycle lock. Release it as soon as the protected file
// verification and its database transaction are complete.
type Lock struct {
	file *os.File
	path string
}

// Acquire takes the exclusive lifecycle lock under root (the canonical asset
// directory, normally <dataDir>/assets). It blocks until the lock is available
// or ctx is done, then returns a held Lock. On error nothing is held.
func Acquire(ctx context.Context, root string) (*Lock, error) {
	if root == "" {
		return nil, fmt.Errorf("acquire asset lifecycle lock: empty asset root")
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("acquire asset lifecycle lock: %w", err)
	}
	path := filepath.Join(root, LockFileName)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open asset lifecycle lock: %w", err)
	}
	for {
		err = lockFile(file)
		if err == nil {
			break
		}
		if !isLockBusy(err) {
			_ = file.Close()
			return nil, fmt.Errorf("lock asset lifecycle lock: %w", err)
		}
		timer := time.NewTimer(retryInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			_ = file.Close()
			return nil, fmt.Errorf("asset lifecycle lock busy: %w", ctx.Err())
		case <-timer.C:
		}
	}
	// Best-effort ownership record for operators; the OS lock is authoritative.
	_, _ = file.WriteAt([]byte(fmt.Sprintf("pid=%d held=%s\n", os.Getpid(), time.Now().UTC().Format(time.RFC3339))), 0)
	return &Lock{file: file, path: path}, nil
}

// Release releases the OS lock and closes the lock file. It is safe to call
// more than once and on a nil Lock. A crash or killed process releases the lock
// automatically without calling Release.
func (l *Lock) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	file := l.file
	l.file = nil
	if err := unlockFile(file); err != nil {
		_ = file.Close()
		return fmt.Errorf("unlock asset lifecycle lock: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close asset lifecycle lock: %w", err)
	}
	return nil
}

// Path returns the lock file path, or "" for a nil Lock.
func (l *Lock) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// WithLock acquires the lifecycle lock, runs fn while holding it and always
// releases it, including when fn panics. It returns fn's error, or the acquire
// error when the lock cannot be taken.
func WithLock(ctx context.Context, root string, fn func() error) (err error) {
	lock, err := Acquire(ctx, root)
	if err != nil {
		return err
	}
	defer func() {
		if releaseErr := lock.Release(); releaseErr != nil && err == nil {
			err = releaseErr
		}
	}()
	return fn()
}
