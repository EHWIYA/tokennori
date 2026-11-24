package lock

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestLock(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lock")
	a, e := Acquire(p)
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	_, e = Acquire(p)
	if !errors.Is(e, ErrLocked) {
		t.Fatal(e)
	}
}
