package prefs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"
)

// stubRenameSleep records the waits and hands each one to onWait instead of sleeping.
func stubRenameSleep(t *testing.T, onWait func(time.Duration)) *[]time.Duration {
	t.Helper()
	waits := new([]time.Duration)
	old := renameSleep
	renameSleep = func(d time.Duration) {
		*waits = append(*waits, d)
		if onWait != nil {
			onWait(d)
		}
	}
	t.Cleanup(func() { renameSleep = old })
	return waits
}

func total(waits []time.Duration) time.Duration {
	var sum time.Duration
	for _, d := range waits {
		sum += d
	}
	return sum
}

func TestRenameWaitsAreRandomWithinAGrowingStep(t *testing.T) {
	steps := []time.Duration{10, 20, 40, 80, 160, 200, 200, 200}
	firsts := map[time.Duration]bool{}
	waits := stubRenameSleep(t, nil)
	for round := 0; round < 100; round++ {
		*waits = nil
		tries := 0
		err := retryRename(func() error {
			if tries++; tries <= len(steps) {
				return fs.ErrPermission
			}
			return nil
		})
		if err != nil || len(*waits) != len(steps) {
			t.Fatalf("round %d: %v after waits %v, want %d waits and no error", round, err, *waits, len(steps))
		}
		for i, d := range *waits {
			if step := steps[i] * time.Millisecond; d < step/2 || d > step {
				t.Fatalf("round %d: wait %d was %s, want between %s and %s", round, i+1, d, step/2, step)
			}
		}
		firsts[(*waits)[0]] = true
	}
	if len(firsts) < 2 {
		t.Fatalf("every first wait was the same length (%v): waiters that fail together would try again together", firsts)
	}
}

func TestRenameOutlastsAFileHeldForASecond(t *testing.T) {
	waits := stubRenameSleep(t, nil)
	err := retryRename(func() error {
		if total(*waits) < time.Second {
			return fs.ErrPermission
		}
		return nil
	})
	if err != nil {
		t.Fatalf("gave up after waiting %s over %d waits: %v", total(*waits), len(*waits), err)
	}
}

func TestRenameGivesUpAfterThreeSecondsOfWaiting(t *testing.T) {
	waits := stubRenameSleep(t, nil)
	held := errors.New("held")
	tries := 0
	err := retryRename(func() error { tries++; return held })
	if err != held {
		t.Fatalf("error = %v, want the last failure", err)
	}
	if got := total(*waits); got != 3*time.Second || tries != len(*waits)+1 {
		t.Fatalf("waited %s over %d waits with %d tries, want 3s and one try more than waits", got, len(*waits), tries)
	}
}

func TestRenameReturnsAMissingFileAtOnce(t *testing.T) {
	waits := stubRenameSleep(t, nil)
	tries := 0
	err := retryRename(func() error { tries++; return fs.ErrNotExist })
	if !errors.Is(err, fs.ErrNotExist) || tries != 1 || len(*waits) != 0 {
		t.Fatalf("%v after %d tries and waits %v, want one try and no wait", err, tries, *waits)
	}
}

func TestSaveOutlastsAReaderThatHoldsTheFileForASecond(t *testing.T) {
	home := t.TempDir()
	if err := Save(home, Prefs{EnabledNames: []string{"claude"}}); err != nil {
		t.Fatal(err)
	}
	// Windows refuses to replace a file another process has open.
	f, err := os.Open(filepath.Join(home, "backends.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var waited time.Duration
	released := false
	stubRenameSleep(t, func(d time.Duration) {
		if released {
			// A real wait, so that anything else that opens the file for a moment can let go.
			time.Sleep(d)
			return
		}
		if waited += d; waited >= time.Second {
			f.Close()
			released = true
		}
	})
	want := Prefs{EnabledNames: []string{"codex"}}
	if err := Save(home, want); err != nil {
		t.Fatalf("save while the file was held for a second of waiting: %v", err)
	}
	if runtime.GOOS == "windows" && !released {
		t.Fatal("the open file never refused the rename, so the wait was not exercised")
	}
	if p, err := Load(home); err != nil || !reflect.DeepEqual(p, want) {
		t.Fatalf("after save: %+v, %v", p, err)
	}
}

func TestSaveGivesUpOnATargetThatNeverFreesAfterThreeSecondsOfWaiting(t *testing.T) {
	home := t.TempDir()
	// A folder with something in it can never be replaced by a file, on any system.
	if err := os.MkdirAll(filepath.Join(home, "backends.json", "in the way"), 0o700); err != nil {
		t.Fatal(err)
	}
	waits := stubRenameSleep(t, nil)
	if err := Save(home, Prefs{EnabledNames: []string{"codex"}}); err == nil {
		t.Fatal("saved over a folder")
	}
	if got := total(*waits); got != 3*time.Second {
		t.Fatalf("waited %s over %d waits, want 3s", got, len(*waits))
	}
	if left, _ := filepath.Glob(filepath.Join(home, ".backends-*.json")); len(left) != 0 {
		t.Fatalf("the temporary file was left behind: %v", left)
	}
}

func TestAnUnreadableFileIsStillReportedAfterTheReadsOwnWait(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "backends.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	waits := stubRenameSleep(t, nil)
	if _, err := Raw(home); err == nil {
		t.Fatal("read a folder as the preferences file")
	}
	if len(*waits) != 0 {
		t.Fatalf("the read used the rename's longer wait: %v", *waits)
	}
}
