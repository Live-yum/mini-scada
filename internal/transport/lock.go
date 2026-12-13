package transport

import (
	"fmt"
	"os"
	"path/filepath"
)

// dataDirLock is an exclusive, process-lifetime lock on the configured data
// directory. SQLite allows only one writer; a second server process on the same
// directory would still start and interleave caches, queues and revision
// counters. The OS-level lock makes that misconfiguration fail closed with a
// clear error instead of silently corrupting state. This is not multi-instance
// coordination or HA: a second instance on a different directory is still
// unsupported by design.
type dataDirLock struct {
	file *os.File
}

func acquireDataDirLock(dir string) (*dataDirLock, error) {
	path := filepath.Join(dir, "server.lock")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("打开数据目录锁失败: %w", err)
	}
	if err := lockFile(file); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("数据目录已被另一个 Mini SCADA 进程使用（%s）；请停止另一进程或改用其他数据目录: %w", dir, err)
	}
	_, _ = file.WriteString(fmt.Sprintf("pid=%d\n", os.Getpid()))
	_ = file.Sync()
	return &dataDirLock{file: file}, nil
}

func (l *dataDirLock) release() {
	if l == nil || l.file == nil {
		return
	}
	_ = unlockFile(l.file)
	_ = l.file.Close()
	l.file = nil
}
