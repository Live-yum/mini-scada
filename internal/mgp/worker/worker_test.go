package worker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"mini-scada/internal/mgp"
)

func fixtureData(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "testdata", "fixtures", "fixture_text.mgp"))
	if err != nil {
		t.Fatalf("fixture 缺失: %v", err)
	}
	return data
}

func TestRunWorkerConversion(t *testing.T) {
	result, err := Run(context.Background(), fixtureData(t), mgp.ModeEditable, t.TempDir())
	if err != nil {
		t.Fatalf("worker Run: %v", err)
	}
	if result.Manifest.SchemaVersion != 1 || len(result.EditableHT) == 0 || len(result.PreviewPNG) == 0 {
		t.Fatalf("worker 输出不完整: %+v", result.Manifest)
	}
	if result.Manifest.SourceSHA256 == "" {
		t.Fatal("worker 清单缺少源摘要")
	}
}

func TestRunWorkerArtifactsMatchInProcess(t *testing.T) {
	source := fixtureData(t)
	for _, mode := range []string{mgp.ModeEditable, mgp.ModeAppearance, mgp.ModeHybrid} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			want, err := mgp.ConvertContext(ctx, source, mode)
			if err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			got, err := Run(ctx, source, mode, home)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatal("small worker artifacts and manifest must remain byte-equal to legacy output")
			}
			entries, err := os.ReadDir(home)
			if err != nil || len(entries) != 0 {
				t.Fatalf("worker did not clean up its private files: %d %v", len(entries), err)
			}
		})
	}
}

// The local performance gate can also exercise the real Go parser/worker on
// the same generated large fixtures as the end-to-end acceptance. Requiring
// explicitly provided fixtures keeps large binaries out of the repository.
func TestRunWorkerOptionalLargeSyntheticArtifacts(t *testing.T) {
	for _, tc := range []struct {
		name, env string
		picture   bool
	}{
		{"large rectangle source", "MINISCADA_MGP_TEST_LARGE_VECTOR_FILE", false},
		{"large PNG source", "MINISCADA_MGP_TEST_LARGE_PNG_FILE", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := os.Getenv(tc.env)
			if path == "" {
				t.Skip("synthetic local performance fixture not configured")
			}
			source, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, mode := range []string{mgp.ModeEditable, mgp.ModeAppearance, mgp.ModeHybrid} {
				t.Run(mode, func(t *testing.T) {
					ctx := context.Background()
					want, err := mgp.ConvertContext(ctx, source, mode)
					if err != nil {
						t.Fatal(err)
					}
					if tc.picture {
						if !bytes.Contains(want.EditableHT, []byte("data:image/png;base64,")) || len(source) < 1<<20 {
							t.Fatal("fixture is not a large PNG conversion")
						}
					} else if want.Manifest.Parsed < 4095 {
						t.Fatal("fixture does not exercise the record threshold")
					}
					got, err := Run(ctx, source, mode, t.TempDir())
					if err != nil {
						t.Fatal(err)
					}
					if !tc.picture && mode == mgp.ModeEditable {
						for i := range want.Manifest.Files {
							file := &want.Manifest.Files[i]
							if file.Name != "editable.ht.json" {
								continue
							}
							var compact bytes.Buffer
							if err := json.Compact(&compact, want.EditableHT); err != nil || compact.Len() >= len(want.EditableHT) {
								t.Fatalf("large vector fixture could not distinguish compaction: %v", err)
							}
							want.EditableHT = compact.Bytes()
							sum := sha256.Sum256(want.EditableHT)
							file.Size, file.SHA256 = int64(len(want.EditableHT)), hex.EncodeToString(sum[:])
						}
					}
					if !reflect.DeepEqual(got, want) {
						t.Fatal("worker did not select the expected HT format and preserve the remaining artifacts")
					}
				})
			}
		})
	}
}

func TestRunWorkerCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	home := t.TempDir()
	if _, err := Run(ctx, fixtureData(t), mgp.ModeEditable, home); err == nil {
		t.Fatal("已取消的 context 应返回错误")
	}
	entries, err := os.ReadDir(home)
	if err != nil || len(entries) != 0 {
		t.Fatalf("cancelled worker left private output files: %d %v", len(entries), err)
	}
	if time.Since(started) > 10*time.Second {
		t.Fatalf("取消未及时返回: %v", time.Since(started))
	}
}

func TestRunWorkerTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := Run(ctx, fixtureData(t), mgp.ModeHybrid, t.TempDir()); err == nil {
		t.Fatal("超时 context 应返回错误")
	}
	if time.Since(started) > 20*time.Second {
		t.Fatalf("超时未及时返回: %v", time.Since(started))
	}
}

func TestRunWorkerRejectsOversizeInput(t *testing.T) {
	if _, err := Run(context.Background(), make([]byte, maxInputBytes+1), mgp.ModeEditable, ""); err == nil {
		t.Fatal("超大输入应拒绝")
	}
}
