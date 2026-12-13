package transport

import "testing"

func TestDataDirLockRejectsSecondHolder(t *testing.T) {
	dir := t.TempDir()
	first, err := acquireDataDirLock(dir)
	if err != nil {
		t.Fatalf("首次加锁: %v", err)
	}
	if _, err = acquireDataDirLock(dir); err == nil {
		first.release()
		t.Fatal("同一数据目录第二个锁应失败")
	}
	first.release()
	second, err := acquireDataDirLock(dir)
	if err != nil {
		t.Fatalf("释放后应能重新加锁: %v", err)
	}
	second.release()
}
