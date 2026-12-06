package main

import (
	"path/filepath"
	"testing"
)

func TestAcquireTUILockDetectsSecondInstance(t *testing.T) {
	db := filepath.Join(t.TempDir(), "dxh.db")
	release, held := acquireTUILock(db)
	if !held {
		t.Fatalf("first lock should be acquired")
	}
	if _, held2 := acquireTUILock(db); held2 {
		t.Fatalf("second lock on the same db must report another instance")
	}
	release()
	release3, held3 := acquireTUILock(db)
	if !held3 {
		t.Fatalf("lock should be acquirable after release")
	}
	release3()
}
