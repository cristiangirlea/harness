package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cristiangirlea/harness/internal/prefs/prefstest"
)

// holdStagedPlugin opens the staged executable the way a scanner does: sharing everything.
func holdStagedPlugin(t *testing.T, stage string) (release func()) {
	t.Helper()
	name, err := syscall.UTF16PtrFromString(filepath.Join(stage, "hrn-echo.exe"))
	if err != nil {
		t.Fatal(err)
	}
	const shareAll = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ, shareAll, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatalf("hold the staged plugin: %v", err)
	}
	held := true
	release = func() {
		if held {
			held = false
			_ = syscall.CloseHandle(handle)
		}
	}
	t.Cleanup(release)
	return release
}

// stubStageRename holds the staged folder from the first rename on and records every wait.
func stubStageRename(t *testing.T, onWait func(release func(), d time.Duration)) (renames *int, waits *[]time.Duration) {
	t.Helper()
	renames, waits = new(int), new([]time.Duration)
	release := func() {}
	realRename, realSleep := stageRename, stageRenameSleep
	t.Cleanup(func() { stageRename, stageRenameSleep = realRename, realSleep })
	stageRename = func(from, to string) error {
		if *renames++; *renames == 1 {
			release = holdStagedPlugin(t, from)
		}
		return os.Rename(from, to)
	}
	stageRenameSleep = func(d time.Duration) {
		*waits = append(*waits, d)
		onWait(release, d)
	}
	return renames, waits
}

func TestPluginInstallWaitsOutABriefHoldOnTheStagedFolder(t *testing.T) {
	home := useEmptyPluginHome(t)
	prefstest.OrgPath(t)
	fakePluginRelease(t, "v1", "/repos/owner/hrn-echo/releases/latest", "")
	// The waits are real here: another program may hold the new executable for a moment too.
	renames, waits := stubStageRename(t, func(release func(), d time.Duration) { release(); time.Sleep(d) })
	if _, _, err := runPluginCommand(t, "", 0, "install", "owner/hrn-echo", "--json"); err != nil {
		t.Fatal(err)
	}
	if *renames < 2 || *renames != len(*waits)+1 {
		t.Errorf("renames = %d, waits = %v, want a rename after every wait and at least one wait", *renames, *waits)
	}
	if got := installedPluginEntries(t, home); len(got) != 1 || got[0] != "echo" {
		t.Fatalf("plugins after the install = %v, want only echo", got)
	}
	for _, name := range []string{"hrn-echo.exe", pluginInstallRecordName} {
		if _, err := os.Stat(filepath.Join(home, "plugins", "echo", name)); err != nil {
			t.Error(err)
		}
	}
}

func TestPluginInstallGivesUpOnAStagedFolderThatStaysHeld(t *testing.T) {
	home := useEmptyPluginHome(t)
	prefstest.OrgPath(t)
	fakePluginRelease(t, "v1", "/repos/owner/hrn-echo/releases/latest", "")
	renames, waits := stubStageRename(t, func(func(), time.Duration) {})
	_, _, err := runPluginCommand(t, "", 1, "install", "owner/hrn-echo")
	if !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), ".staging-") {
		t.Fatalf("error = %v, want the refused rename of the staged folder", err)
	}
	var waited time.Duration
	for _, d := range *waits {
		waited += d
	}
	if waited != 2*time.Second || *renames != len(*waits)+1 {
		t.Errorf("waited %v over %d waits with %d renames, want 2s and one rename more than waits", waited, len(*waits), *renames)
	}
	if got := installedPluginEntries(t, home); len(got) != 0 {
		t.Fatalf("plugins after the failed install = %v, want none", got)
	}
	requireNoPluginRuns(t)
}
