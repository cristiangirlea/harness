package prefs

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// stubLoadSleep records a load's waits and hands each one to onWait instead of sleeping.
func stubLoadSleep(t *testing.T, onWait func(time.Duration)) *[]time.Duration {
	t.Helper()
	waits := new([]time.Duration)
	old := loadSleep
	loadSleep = func(d time.Duration) {
		*waits = append(*waits, d)
		if onWait != nil {
			onWait(d)
		}
	}
	t.Cleanup(func() { loadSleep = old })
	return waits
}

func stubRenameFile(t *testing.T, rename func(from, to string) error) {
	t.Helper()
	old := renameFile
	renameFile = rename
	t.Cleanup(func() { renameFile = old })
}

// markersIn lists the markers saves leave in home.
func markersIn(t *testing.T, home string) []string {
	t.Helper()
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".backends-saving-") {
			names = append(names, e.Name())
		}
	}
	return names
}

// plantMarker leaves a marker in home as a save of that age would.
func plantMarker(t *testing.T, home, name string, age time.Duration) string {
	t.Helper()
	path := filepath.Join(home, ".backends-saving-"+name)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-age)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadDuringASaveWaitsForTheNewFileInsteadOfReturningTheDefaults(t *testing.T) {
	home := t.TempDir()
	if err := Save(home, Prefs{EnabledNames: []string{"claude"}}); err != nil {
		t.Fatal(err)
	}
	want := Prefs{EnabledNames: []string{"codex"}}
	waiting := make(chan struct{})
	var once sync.Once
	stubLoadSleep(t, func(d time.Duration) {
		once.Do(func() { close(waiting) })
		// A real wait, so the load cannot use up its patience before the rename lands.
		time.Sleep(d)
	})
	type loaded struct {
		p   Prefs
		err error
	}
	result := make(chan loaded, 1)
	var load sync.Once
	stubRenameFile(t, func(from, to string) error {
		// Windows leaves the name absent for a moment inside a rename; this holds that moment open.
		if err := os.Remove(to); err != nil && !os.IsNotExist(err) {
			return err
		}
		// A refused rename is tried again, so the load starts once.
		load.Do(func() {
			go func() {
				p, err := Load(home)
				result <- loaded{p, err}
			}()
			select {
			case <-waiting:
			case got := <-result:
				result <- got
			case <-time.After(30 * time.Second):
			}
		})
		return os.Rename(from, to)
	})
	if err := Save(home, want); err != nil {
		t.Fatal(err)
	}
	if got := <-result; got.err != nil || !reflect.DeepEqual(got.p, want) {
		t.Fatalf("a load inside the save's rename got %+v, %v; want the saved %+v", got.p, got.err, want)
	}
}

func TestLoadWithNoFileAndNoSaveUnderWayAnswersWithoutWaiting(t *testing.T) {
	home := t.TempDir()
	waits := stubLoadSleep(t, nil)
	if p, err := Load(home); err != nil || !reflect.DeepEqual(p, Prefs{}) {
		t.Fatalf("no file: %+v, %v", p, err)
	}
	if _, err := Raw(home); !os.IsNotExist(err) {
		t.Fatalf("raw read of no file: %v, want it reported missing", err)
	}
	if len(*waits) != 0 {
		t.Fatalf("waited %v with no save under way", *waits)
	}
}

func TestLoadIgnoresAMarkerLeftBehindByASaveThatDied(t *testing.T) {
	home := t.TempDir()
	plantMarker(t, home, "died", time.Minute)
	waits := stubLoadSleep(t, nil)
	if p, err := Load(home); err != nil || !reflect.DeepEqual(p, Prefs{}) {
		t.Fatalf("no file and an old marker: %+v, %v", p, err)
	}
	if len(*waits) != 0 {
		t.Fatalf("waited %v on a marker a minute old", *waits)
	}
}

func TestLoadStopsWaitingAfterTwoSecondsForASaveThatNeverLands(t *testing.T) {
	home := t.TempDir()
	plantMarker(t, home, "stuck", 0)
	waits := stubLoadSleep(t, nil)
	if p, err := Load(home); err != nil || !reflect.DeepEqual(p, Prefs{}) {
		t.Fatalf("no file and a fresh marker: %+v, %v", p, err)
	}
	if got := total(*waits); got != 2*time.Second {
		t.Fatalf("waited %s over %d waits, want 2s", got, len(*waits))
	}
	for i, wait := range *waits {
		if wait != 10*time.Millisecond {
			t.Fatalf("wait %d was %s, want a look every 10ms", i+1, wait)
		}
	}
}

func TestLoadCountsAMarkerAsASaveUnderWayForFifteenSeconds(t *testing.T) {
	for _, c := range []struct {
		name     string
		age      time.Duration
		underWay bool
	}{
		{"ten seconds old", 10 * time.Second, true},
		{"twenty seconds old", 20 * time.Second, false},
		{"dated an hour ahead", -time.Hour, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			plantMarker(t, home, "other", c.age)
			waits := stubLoadSleep(t, nil)
			if p, err := Load(home); err != nil || !reflect.DeepEqual(p, Prefs{}) {
				t.Fatalf("no file: %+v, %v", p, err)
			}
			if waited := len(*waits) > 0; waited != c.underWay {
				t.Fatalf("waited %s, want a wait: %v", total(*waits), c.underWay)
			}
		})
	}
}

func TestLoadLooksAgainWhenTheSaveLandedBetweenItsReadAndItsLookForAMarker(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "backends.json")
	waits := stubLoadSleep(t, nil)
	reads := 0
	old := readFile
	readFile = func(name string) ([]byte, error) {
		if reads++; reads == 1 {
			// The save lands right after this read found nothing, and its marker is gone before the load looks.
			if err := os.WriteFile(path, []byte(`{"enabled":["codex"]}`), 0o600); err != nil {
				t.Error(err)
			}
			return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
		}
		return os.ReadFile(name)
	}
	t.Cleanup(func() { readFile = old })
	want := Prefs{EnabledNames: []string{"codex"}}
	if p, err := Load(home); err != nil || !reflect.DeepEqual(p, want) {
		t.Fatalf("got %+v, %v after %d reads; want the saved %+v", p, err, reads, want)
	}
	if len(*waits) != 0 {
		t.Fatalf("waited %v though the file was there on the second look", *waits)
	}
}

func TestSaveKeepsAMarkerInPlaceDuringTheRenameAndRemovesItAfter(t *testing.T) {
	home := t.TempDir()
	var during []string
	stubRenameFile(t, func(from, to string) error {
		during = markersIn(t, home)
		return os.Rename(from, to)
	})
	if err := Save(home, Prefs{EnabledNames: []string{"codex"}}); err != nil {
		t.Fatal(err)
	}
	if len(during) != 1 {
		t.Fatalf("markers during the rename: %v, want one", during)
	}
	if after := markersIn(t, home); len(after) != 0 {
		t.Fatalf("markers left after the save: %v", after)
	}
}

func TestSaveClearsMarkersOfSavesThatDiedAndLeavesFreshOnes(t *testing.T) {
	home := t.TempDir()
	plantMarker(t, home, "died", time.Minute)
	plantMarker(t, home, "ahead", -time.Hour)
	plantMarker(t, home, "another-save", 0)
	if err := Save(home, Prefs{EnabledNames: []string{"codex"}}); err != nil {
		t.Fatal(err)
	}
	if got := markersIn(t, home); !reflect.DeepEqual(got, []string{".backends-saving-another-save"}) {
		t.Fatalf("markers after the save: %v, want only the fresh one of another save", got)
	}
}

func TestSaveThatFailsRemovesItsMarker(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "backends.json", "in the way"), 0o700); err != nil {
		t.Fatal(err)
	}
	stubRenameSleep(t, nil)
	if err := Save(home, Prefs{EnabledNames: []string{"codex"}}); err == nil {
		t.Fatal("saved over a folder")
	}
	if left := markersIn(t, home); len(left) != 0 {
		t.Fatalf("markers left after a failed save: %v", left)
	}
}
