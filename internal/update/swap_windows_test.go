package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	lock := filepath.Join(filepath.Dir(target), lockName)
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	hold(t, lock, 300*time.Millisecond)
	hold(t, target, 600*time.Millisecond)
	backup, err := Swap(ctx, target, candidate, parse(t, oldLine), parse(t, newLine), stamp, version)
	if err != nil {
		t.Fatalf("swap: %v", err)
	}
	hold(t, target, 300*time.Millisecond)
	hold(t, backup, 600*time.Millisecond)
	if got, err := Rollback(ctx, target, parse(t, newLine), stamp.Add(time.Minute), version); err != nil || got.Line != oldLine {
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

func TestTwoUpdatesThatWaitForTheSameFileKeepTheOldBuild(t *testing.T) {
	target, candidate, version := installation(t)
	before, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	hold(t, target, 300*time.Millisecond)
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Go(func() {
			time.Sleep(time.Duration(i) * 25 * time.Millisecond)
			_, _ = Swap(context.Background(), target, candidate, parse(t, oldLine), parse(t, newLine), stamp, version)
		})
	}
	wg.Wait()
	backup := filepath.Join(filepath.Dir(target), BackupName(target, parse(t, oldLine), stamp))
	if got, err := os.ReadFile(backup); err != nil || string(got) != string(before) {
		t.Errorf("the backup no longer holds the old build (%v)", err)
	}
}

func TestInstallAndRestoreOutlastAFileThatIsBrieflyHeld(t *testing.T) {
	target, candidate, _ := installation(t)
	// Replacing a file somebody has open is refused as "access denied".
	hold(t, target, 300*time.Millisecond)
	if err := install(candidate, target); err != nil {
		t.Fatalf("install: %v", err)
	}
	cause := errors.New("cause")
	hold(t, target, 600*time.Millisecond)
	hold(t, candidate, 900*time.Millisecond)
	if err := restore(candidate, target, cause); !errors.Is(err, cause) || !strings.Contains(err.Error(), "the old binary was put back") {
		t.Fatalf("restore: %v", err)
	}
}

func TestARollbackThatCannotBeUndoneSaysWhereTheBinaryIs(t *testing.T) {
	old := renameBudget
	renameBudget = 200 * time.Millisecond
	t.Cleanup(func() { renameBudget = old })
	target, candidate, version := installation(t)
	ctx := context.Background()
	backup, err := Swap(ctx, target, candidate, parse(t, oldLine), parse(t, newLine), stamp, version)
	if err != nil {
		t.Fatal(err)
	}
	hold(t, backup, time.Hour)
	// A folder takes the binary's name as soon as the binary is moved aside.
	go func() {
		for os.Mkdir(target, 0o755) != nil {
			time.Sleep(time.Millisecond)
		}
	}()
	_, err = Rollback(ctx, target, parse(t, newLine), stamp.Add(time.Minute), version)
	if err == nil || !strings.Contains(err.Error(), "the current binary could not be put back from ") || !strings.Contains(err.Error(), ".rolledback") {
		t.Errorf("err = %v, want the place of the current binary", err)
	}
}
