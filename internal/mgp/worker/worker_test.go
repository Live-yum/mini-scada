package worker

import (
	"context"
	"os"
	"path/filepath"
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

func TestRunWorkerCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	if _, err := Run(ctx, fixtureData(t), mgp.ModeEditable, t.TempDir()); err == nil {
		t.Fatal("已取消的 context 应返回错误")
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
