package transport

import (
	"encoding/csv"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mini-scada/internal/historian"
)

type contractInterruption struct {
	pause, resume func()
	exitBeforeAck bool
}

func TestSampleContractContinuesWhileHistoryUnavailable(t *testing.T) {
	paused := false
	runSampleContract(t, "", nil, nil, &contractInterruption{
		pause: func() { paused = true },
		resume: func() {
			if !paused {
				t.Fatal("resume without pause")
			}
			paused = false
		},
	})
	if paused {
		t.Fatal("outage never ended")
	}
}

// The test exchanges fixed markers with its disposable hosted runner only.
// It has no Docker command, database credentials from the environment, project
// name or container ID to pass through to an external process.
func TestSampleContractDuringIoTDBRestart(t *testing.T) {
	port, dir := os.Getenv("MINISCADA_TEST_IOTDB_PORT"), os.Getenv("MINISCADA_TEST_IOTDB_CONTROL")
	if dir == "" || port == "" {
		t.Skip("isolated database restart controller not configured")
	}
	interruption := ownedContractInterruption(t, dir, "control")
	open := func() *historian.IoTDB {
		t.Helper()
		store, err := historian.NewIoTDB(historian.Config{Host: "127.0.0.1", Port: port, Username: "root", Password: "root", PoolSize: 1, TimeoutMS: 1500})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(store.Close)
		return store
	}
	runSampleContract(t, fmt.Sprintf("%032x", time.Now().UnixNano()), open(), open(), interruption)
}

func ownedContractInterruption(t *testing.T, dir, controller string) *contractInterruption {
	t.Helper()
	temp := os.Getenv("RUNNER_TEMP")
	if (controller != "control" && controller != "control-process") || os.Getenv("GITHUB_ACTIONS") != "true" ||
		os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || !filepath.IsAbs(temp) || dir != filepath.Join(temp, "iotdb-loopback", controller) {
		t.Fatal("requires this run's isolated controller")
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		t.Fatal("controller must be a private real directory")
	}
	handshake := func(request, ack string) {
		t.Helper()
		marker := filepath.Join(dir, ack)
		if _, err := os.Lstat(marker); !os.IsNotExist(err) {
			t.Fatal("stale controller acknowledgement")
		}
		file, err := os.OpenFile(filepath.Join(dir, request), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if err = file.Close(); err != nil {
			t.Fatal(err)
		}
		deadline := time.NewTimer(150 * time.Second)
		defer deadline.Stop()
		poll := time.NewTicker(100 * time.Millisecond)
		defer poll.Stop()
		for {
			if info, err := os.Lstat(marker); err == nil && info.Mode().IsRegular() {
				return
			} else if !os.IsNotExist(err) {
				t.Fatal("invalid controller response")
			}
			select {
			case <-deadline.C:
				t.Fatalf("controller did not acknowledge %s", request)
			case <-poll.C:
			}
		}
	}
	return &contractInterruption{
		pause:  func() { handshake("pause", "offline") },
		resume: func() { handshake("resume", "writable") },
	}
}

func verifyReplayedHTTP(t *testing.T, h viewHarness, history *historyRuntime, store *historian.IoTDB, id string, start, end int64, expected []historian.Sample) {
	t.Helper()
	history.mu.Lock()
	previous := history.store
	history.store = store
	history.mu.Unlock()
	defer func() { history.mu.Lock(); history.store = previous; history.mu.Unlock() }()
	iso := func(ms int64) string { return time.UnixMilli(ms).UTC().Format(time.RFC3339Nano) }
	body := map[string]any{"pointIds": []string{id}, "start": iso(start), "end": iso(end), "mode": "raw", "limit": max(500, len(expected))}
	const path = "/api/v1/values/history"
	type sample struct {
		Time, SourceTime, ReceivedTime, Quality, RawQuality string
		SourceKind                                          int32
		Value                                               any
		GoodCount, BadCount                                 int
	}
	query := func() []sample {
		t.Helper()
		res := h.do("POST", path, body, true)
		if res.Code != 200 {
			t.Fatalf("history %v HTTP %d", body["mode"], res.Code)
		}
		var out struct {
			Items []struct {
				PointID string
				Samples []sample
			}
			NextCursor string
			Truncated  bool
		}
		h.data(res, &out)
		if len(out.Items) != 1 || out.Items[0].PointID != id || out.Truncated || out.NextCursor != "" {
			t.Fatal("missing or truncated history projection")
		}
		return out.Items[0].Samples
	}
	raw := query()
	export := h.do("POST", path+"/export", body, true)
	if export.Code != 200 {
		t.Fatalf("history export HTTP %d", export.Code)
	}
	csvRows, err := csv.NewReader(export.Body).ReadAll()
	if err != nil || len(csvRows) != len(expected)+1 || len(raw) != len(expected) {
		t.Fatalf("history projection sizes: raw=%d CSV=%d read=%d err=%v", len(raw), len(csvRows), len(expected), err)
	}
	good := 0
	var sum float64
	for i, want := range expected {
		actual := raw[i]
		if actual.Time != iso(want.TimeMS) || actual.SourceTime != iso(want.SourceMS) || actual.ReceivedTime != iso(want.ReceivedMS) || actual.Value != want.Value || actual.Quality != want.Quality || actual.RawQuality != want.RawQuality || actual.SourceKind != want.SourceKind {
			t.Fatalf("raw history row %d differs", i)
		}
		row := csvRows[i+1]
		cell := ""
		if want.Value != nil {
			cell = fmt.Sprint(want.Value)
		}
		if len(row) != 10 || row[0] != id || row[3] != "float64" || row[4] != actual.Time || row[5] != actual.SourceTime || row[6] != actual.ReceivedTime || row[7] != actual.Quality || row[8] != actual.RawQuality || row[9] != cell {
			t.Fatalf("history CSV row %d differs", i)
		}
		if want.Quality == "good" {
			good++
			sum += want.Value.(float64)
		}
	}
	body["mode"] = "aggregate"
	body["aggregation"] = "avg"
	body["bucketMs"] = end - start
	bucket := query()
	if len(bucket) != 1 || bucket[0].Time != iso(start) || bucket[0].GoodCount != good || bucket[0].BadCount != len(expected)-good || good == 0 {
		t.Fatal("history aggregate counts differ")
	}
	average, ok := bucket[0].Value.(float64)
	if !ok || math.Abs(average-sum/float64(good)) > 1e-10 {
		t.Fatal("history average includes non-Good samples or lost values")
	}
}
