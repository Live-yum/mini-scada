package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"mini-scada/internal/historian"
)

// The subprocess owns its temporary store. An abrupt exit from inside Write
// prevents Flush from entering its local acknowledgement transaction. This is
// a process boundary, not a power-loss durability claim or a remote stop test.
const contractExitCode = 83
const contractOracle = "contract-expected.json"

func (state contractCheckpoint) exitBeforeAcknowledgement(t *testing.T, ctx context.Context, dir string, q historian.Queue, store *historian.IoTDB) {
	t.Helper()
	count := len(state.Attempted) + 1
	_, err := q.Flush(ctx, contractHistorySink(func(ctx context.Context, batch []historian.Record) error {
		if t.Failed() || len(batch) != count || len(state.Pending) < count+2 {
			t.Fatal("invalid crash boundary")
		}
		for i, id := range state.Attempted {
			if batch[i].ID != id {
				t.Fatal("first attempt out of order")
			}
		}
		last := batch[count-1].Sample
		if last.PointID != state.Point || last.TimeMS != state.Stamp || last.Value != float64(13) {
			t.Fatal("expected first conflicting row")
		}
		if store != nil {
			if err := store.Write(ctx, batch); err != nil {
				return err
			}
		}
		expected, err := json.Marshal(state)
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(dir, contractOracle), expected, 0600); err != nil {
			return err
		}
		os.Exit(contractExitCode) // no cleanup, shutdown barrier, SQLite close or ack
		return nil
	}), count)
	t.Fatalf("did not reach process exit after successful write: %v", err)
}

func TestSampleContractProcessExit(t *testing.T) {
	runProcessBoundary(t, "", "")
}

func TestSampleContractProcessExitWithIoTDB(t *testing.T) {
	port := os.Getenv("MINISCADA_TEST_IOTDB_PORT")
	if port == "" {
		t.Skip("isolated loopback IoTDB not configured")
	}
	runProcessBoundary(t, port, "")
}

// Use one point, one real temporary database and one durable outbox prefix
// across both a confirmed remote outage and a separate process exit.
func TestSampleContractProcessExitAfterIoTDBOutage(t *testing.T) {
	port, controller := os.Getenv("MINISCADA_TEST_IOTDB_PORT"), os.Getenv("MINISCADA_TEST_IOTDB_CONTROL")
	if port == "" || controller == "" {
		t.Skip("isolated database process-recovery controller not configured")
	}
	_ = ownedContractInterruption(t, controller, "control-process")
	runProcessBoundary(t, port, controller)
}

func runProcessBoundary(t *testing.T, port, controller string) {
	t.Helper()
	for _, key := range []string{"MINISCADA_IOTDB_HOST", "MINISCADA_IOTDB_USER", "MINISCADA_IOTDB_PASSWORD"} {
		t.Setenv(key, "")
	}
	open := func() *historian.IoTDB {
		if port == "" {
			return nil
		}
		store, err := historian.NewIoTDB(historian.Config{Host: "127.0.0.1", Port: port, Username: "root", Password: "root", PoolSize: 1, TimeoutMS: 3000})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(store.Close)
		return store
	}
	const mode = "contract-test-abrupt-exit"
	if args := flag.Args(); len(args) == 1 && args[0] == mode {
		interruption := &contractInterruption{pause: func() {}, resume: func() {}}
		var failed *historian.IoTDB
		if controller != "" {
			// Only the ephemeral owner of the fixture responds to these
			// markers. Nothing in this process can stop a database.
			interruption = ownedContractInterruption(t, controller, "control-process")
			failed = open()
		}
		interruption.exitBeforeAck = true
		runSampleContract(t, fmt.Sprintf("%032x", time.Now().UnixNano()), failed, open(), interruption)
		t.Fatal("child returned normally")
	}
	parent := t.TempDir()
	limitTime, childTime := 90*time.Second, "80s"
	if controller != "" {
		// Include Docker readiness and the two finite file handshakes in
		// the child allowance, but remain within the outer CI test budget.
		limitTime, childTime = 270*time.Second, "250s"
	}
	limit, cancel := context.WithTimeout(context.Background(), limitTime)
	defer cancel()
	cmd := exec.CommandContext(limit, os.Args[0], "-test.run=^"+t.Name()+"$", "-test.timeout="+childTime, "-test.v", "--", mode)
	for _, key := range []string{"PATH", "HOME", "USER", "LANG", "SYSTEMROOT", "USERPROFILE", "XDG_RUNTIME_DIR", "PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH", "PLAYWRIGHT_BROWSERS_PATH", "SCADA_CONTRACT_PIXELS", "CI"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	cmd.Env = append(cmd.Env, "TMPDIR="+parent, "TMP="+parent, "TEMP="+parent)
	if port != "" {
		cmd.Env = append(cmd.Env, "MINISCADA_TEST_IOTDB_PORT="+port)
	}
	if controller != "" {
		cmd.Env = append(cmd.Env, "MINISCADA_TEST_IOTDB_CONTROL="+controller,
			"GITHUB_ACTIONS=true", "RUNNER_ENVIRONMENT=github-hosted", "RUNNER_TEMP="+os.Getenv("RUNNER_TEMP"))
	}
	output, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != contractExitCode || bytes.Contains(output, []byte("WARNING: DATA RACE")) {
		t.Fatalf("unexpected child result %v, race=%v", err, bytes.Contains(output, []byte("WARNING: DATA RACE")))
	}

	if os.Getenv("SCADA_CONTRACT_PIXELS") == "1" {
		if !bytes.Contains(output, []byte("browser pixel for Good/12 verified")) {
			t.Fatal("child did not confirm first pixel")
		}
		t.Log("browser pixel for Good/12 verified in child")
	}
	if controller != "" {
		if !bytes.Contains(output, []byte("fresh live observation while database unavailable")) {
			t.Fatal("child did not verify live progress during the remote outage")
		}
		t.Log("child verified live sensor and alarm progress during the real outage")
	}
	var path string
	err = filepath.WalkDir(parent, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == contractOracle && d.Type().IsRegular() {
			if path != "" {
				return errors.New("multiple crash oracles")
			}
			path = p
		}
		return nil
	})
	if err != nil || path == "" {
		t.Fatalf("missing independent crash expectation: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var state contractCheckpoint
	if err = json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	// No service is allowed to depend on the test oracle.
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	store := open()
	drain, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	if store != nil {
		got, truncated, err := store.Query(drain, state.Point, "float64", state.Stamp, state.Stamp+1, 2)
		if err != nil || truncated || len(got) != 1 || got[0].Quality != "good" || got[0].TimeMS != state.Stamp || got[0].Value != float64(13) {
			t.Fatalf("first durable row after process exit: %d rows truncated=%v err=%v", len(got), truncated, err)
		}
		t.Log("fresh IoTDB session read 13 after process exit, before retry")
	}
	state.reopen(t, drain, filepath.Dir(path), store)
	t.Log("abrupt process exit before SQLite acknowledgement: retained prefix and alarm ledger verified")
}
