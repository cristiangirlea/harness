package update

import (
	"context"
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// hold opens name as a virus scanner does, without letting others rename it, and lets go after d.
func hold(t *testing.T, name string, d time.Duration) {
	t.Helper()
	path, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(path, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	release := time.AfterFunc(d, func() {
		defer close(done)
		syscall.CloseHandle(h)
	})
	t.Cleanup(func() {
		if release.Stop() {
			syscall.CloseHandle(h)
			return
		}
		<-done
	})
}

func TestSwapAndRollbackOutlastAFileThatIsBrieflyHeld(t *testing.T) {
	target, candidate, version := installation(t)
	ctx := context.Background()
	hold(t, target, 300*time.Millisecond)
	backup, err := Swap(ctx, target, candidate, parse(t, oldLine), parse(t, newLine), stamp, version)
	if err != nil {
		t.Fatalf("swap: %v", err)
	}
	hold(t, target, 300*time.Millisecond)
	hold(t, backup, 600*time.Millisecond)
	if got, err := Rollback(ctx, target, stamp.Add(time.Minute), version); err != nil || got.Line != oldLine {
		t.Fatalf("rollback: %q, %v", got.Line, err)
	}
}

func TestSwapGivesUpOnAFileThatStaysHeld(t *testing.T) {
	old := renameBudget
	renameBudget = 100 * time.Millisecond
	t.Cleanup(func() { renameBudget = old })
	target, candidate, version := installation(t)
	hold(t, target, time.Hour)
	_, err := Swap(context.Background(), target, candidate, parse(t, oldLine), parse(t, newLine), stamp, version)
	if !errors.Is(err, syscall.Errno(32)) || !strings.Contains(err.Error(), "rename aside: ") {
		t.Errorf("err = %v, want the sharing violation", err)
	}
	if got, err := version(context.Background(), target); err != nil || got.Line != oldLine {
		t.Errorf("the target now says %q, %v; want the old build", got.Line, err)
	}
}

func TestARenameThatCannotWorkFailsAtOnce(t *testing.T) {
	start := time.Now()
	if err := rename(t.TempDir()+`\missing`, t.TempDir()+`\new`); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("err = %v, want not found", err)
	}
	if took := time.Since(start); took > renameBudget/2 {
		t.Errorf("took %s", took)
	}
}
