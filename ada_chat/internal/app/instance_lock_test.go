package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestInstanceLock(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state.json")
	restore := SetStatePath(state)
	defer restore()

	first, err := AcquireInstanceLock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireInstanceLock(); err == nil {
		t.Fatal("第二个实例应被拒绝")
	}
	first.Release()
	again, err := AcquireInstanceLock()
	if err != nil {
		t.Fatalf("释放后应能重新获取: %v", err)
	}
	again.Release()
}

func TestInstanceLockClearsStale(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state.json")
	restore := SetStatePath(state)
	defer restore()

	path := filepath.Join(filepath.Dir(state), "instance.lock")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	lock, err := AcquireInstanceLock()
	if err != nil {
		t.Fatalf("陈旧锁应被清理: %v", err)
	}
	lock.Release()
}
