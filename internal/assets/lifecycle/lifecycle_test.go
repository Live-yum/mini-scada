package lifecycle

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAcquireReleaseAndPersistentLockFile(t *testing.T) {
	root := t.TempDir()
	lock, err := Acquire(context.Background(), root)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if lock.Path() != filepath.Join(root, LockFileName) {
		t.Fatalf("lock path = %q", lock.Path())
	}
	if _, err = os.Stat(filepath.Join(root, LockFileName)); err != nil {
		t.Fatalf("lock file missing while held: %v", err)
	}
	if err = lock.Release(); err != nil {
		t.Fatalf("release: %v", err)
	}
	if err = lock.Release(); err != nil {
		t.Fatalf("double release: %v", err)
	}
	// The lock file stays on disk (removing it would race another process), but
	// the OS lock must be gone so a new holder can take it immediately.
	if _, err = os.Stat(filepath.Join(root, LockFileName)); err != nil {
		t.Fatalf("lock file should persist: %v", err)
	}
	second, err := Acquire(context.Background(), root)
	if err != nil {
		t.Fatalf("re-acquire after release: %v", err)
	}
	if err = second.Release(); err != nil {
		t.Fatalf("release second: %v", err)
	}
}

func TestAcquireTimesOutWhenHeld(t *testing.T) {
	root := t.TempDir()
	held, err := Acquire(context.Background(), root)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer held.Release()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err = Acquire(ctx, root); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline error, got %v", err)
	}
	if elapsed := time.Since(start); elapsed < 100*time.Millisecond {
		t.Fatalf("busy lock returned too early: %v", elapsed)
	}
	if err = held.Release(); err != nil {
		t.Fatalf("release: %v", err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	free, err := Acquire(ctx, root)
	if err != nil {
		t.Fatalf("lock not released by failed acquire: %v", err)
	}
	_ = free.Release()
}

func TestAcquireHonorsCanceledContext(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Acquire(ctx, root); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled error, got %v", err)
	}
}

func TestAcquireRejectsInvalidRoot(t *testing.T) {
	if _, err := Acquire(context.Background(), ""); err == nil {
		t.Fatal("empty root accepted")
	}
	if _, err := Acquire(context.Background(), filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing root accepted")
	}
}

func TestWithLockReleasesOnError(t *testing.T) {
	root := t.TempDir()
	sentinel := errors.New("commit failed")
	err := WithLock(context.Background(), root, func() error { return sentinel })
	if !errors.Is(err, sentinel) {
		t.Fatalf("WithLock error = %v", err)
	}
	lock, err := Acquire(context.Background(), root)
	if err != nil {
		t.Fatalf("lock leaked after failed fn: %v", err)
	}
	_ = lock.Release()
}

func TestWithLockReleasesOnPanic(t *testing.T) {
	root := t.TempDir()
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("panic not propagated")
			}
		}()
		_ = WithLock(context.Background(), root, func() error { panic("boom") })
	}()
	lock, err := Acquire(context.Background(), root)
	if err != nil {
		t.Fatalf("lock leaked after panic: %v", err)
	}
	_ = lock.Release()
}

// TestConcurrentGoroutinesSerialize proves the lock is exclusive inside one
// process too: StoreImage+register and a GC in the same server process still
// must not overlap the final-check/delete window.
func TestConcurrentGoroutinesSerialize(t *testing.T) {
	root := t.TempDir()
	var active, maxActive int32
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				err := WithLock(context.Background(), root, func() error {
					current := atomic.AddInt32(&active, 1)
					for {
						observed := atomic.LoadInt32(&maxActive)
						if current <= observed || atomic.CompareAndSwapInt32(&maxActive, observed, current) {
							break
						}
					}
					time.Sleep(200 * time.Microsecond)
					atomic.AddInt32(&active, -1)
					return nil
				})
				if err != nil {
					t.Errorf("worker lock: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if maxActive != 1 {
		t.Fatalf("critical section was not exclusive: max concurrent holders = %d", maxActive)
	}
}

// TestLifecycleLockIsCrossProcess runs a real second process (this test binary
// re-executed in helper mode) that holds the lock, proves the parent blocks,
// then proves the helper's normal release frees the lock.
func TestLifecycleLockIsCrossProcess(t *testing.T) {
	root := t.TempDir()
	cmd, stdin, stdout := startLifecycleHelper(t, root, "hold")
	readHelperLine(t, stdout, "locked")

	ctx, cancel := context.WithTimeout(context.Background(), 750*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := Acquire(ctx, root); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected another process to hold the lock, got %v", err)
	}
	if elapsed := time.Since(start); elapsed < 500*time.Millisecond {
		t.Fatalf("cross-process acquire returned too early: %v", elapsed)
	}

	if err := stdin.Close(); err != nil {
		t.Fatalf("close helper stdin: %v", err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("helper exit: %v", err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	lock, err := Acquire(ctx, root)
	if err != nil {
		t.Fatalf("lock not released by helper process: %v", err)
	}
	_ = lock.Release()
}

// TestLifecycleLockReleasedOnProcessCrash proves a process that dies while
// holding the lock (os.Exit without Release) leaves no permanent lock: the OS
// drops the lock with the dead handle.
func TestLifecycleLockReleasedOnProcessCrash(t *testing.T) {
	root := t.TempDir()
	cmd, _, stdout := startLifecycleHelper(t, root, "crash")
	readHelperLine(t, stdout, "locked")
	err := cmd.Wait()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 {
		t.Fatalf("helper crash mode: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	lock, err := Acquire(ctx, root)
	if err != nil {
		t.Fatalf("crashed holder left a permanent lock: %v", err)
	}
	_ = lock.Release()
}

// TestLifecycleHelperProcess is not a real test: it is the child process used
// by the cross-process tests above. It only runs when the helper environment
// variables are set.
func TestLifecycleHelperProcess(t *testing.T) {
	mode := os.Getenv("MINISCADA_LIFECYCLE_HELPER")
	if mode == "" {
		t.Skip("helper process for cross-process lock tests")
	}
	root := os.Getenv("MINISCADA_LIFECYCLE_ROOT")
	lock, err := Acquire(context.Background(), root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "helper acquire: %v\n", err)
		os.Exit(11)
	}
	fmt.Println("locked")
	switch mode {
	case "hold":
		_, _ = io.Copy(io.Discard, os.Stdin)
		if err = lock.Release(); err != nil {
			fmt.Fprintf(os.Stderr, "helper release: %v\n", err)
			os.Exit(12)
		}
		fmt.Println("released")
	case "crash":
		// Deliberately exit without Release to simulate a crash/kill.
		os.Exit(3)
	default:
		fmt.Fprintf(os.Stderr, "unknown helper mode %q\n", mode)
		os.Exit(13)
	}
}

func startLifecycleHelper(t *testing.T, root, mode string) (*exec.Cmd, io.WriteCloser, *bufio.Reader) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLifecycleHelperProcess$", "-test.v=false")
	cmd.Env = append(os.Environ(),
		"MINISCADA_LIFECYCLE_HELPER="+mode,
		"MINISCADA_LIFECYCLE_ROOT="+root,
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("helper stdin: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("helper stdout: %v", err)
	}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatalf("start helper: %v", err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	})
	return cmd, stdin, bufio.NewReader(stdout)
}

func readHelperLine(t *testing.T, reader *bufio.Reader, want string) {
	t.Helper()
	type readResult struct {
		line string
		err  error
	}
	done := make(chan readResult, 1)
	go func() {
		line, err := reader.ReadString('\n')
		done <- readResult{line: line, err: err}
	}()
	select {
	case result := <-done:
		if result.err != nil {
			t.Fatalf("read helper stdout: %v", result.err)
		}
		if got := strings.TrimSpace(result.line); got != want {
			t.Fatalf("helper stdout = %q, want %q", got, want)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("timeout waiting for helper process output")
	}
}
