package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/runlog"
)

func TestShowExitCodes(t *testing.T) {
	const missing, empty, broken = "20270101-000000-aaaaaa", "20270101-000000-bbbbbb", "20270101-000000-cccccc"
	const noEvents = "20270101-000000-dddddd"
	t.Setenv("HRN_HOME", t.TempDir())
	w, err := runlog.Create("stub", agent.Task{Prompt: "x"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(agent.Result{Status: agent.StatusOK}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{empty, broken, noEvents} {
		if err := os.Mkdir(filepath.Join(runlog.Root(), id), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(runlog.Root(), broken, "result.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runlog.Root(), noEvents, "result.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := os.Getenv("HRN_HOME")
	nowhere := filepath.Join(t.TempDir(), "nowhere")
	notAFolder := t.TempDir()
	if err := os.WriteFile(filepath.Join(notAFolder, "runs"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, store, id string
		want            int
	}{
		{"recorded", store, w.ID(), 0},
		{"missing", store, missing, 4},
		{"no record files yet", store, empty, 3},
		{"broken record", store, broken, 3},
		{"no events file", store, noEvents, 3},
		{"invalid id", store, "../" + missing, 1},
		{"no runs folder", nowhere, missing, 1},
		{"runs is not a folder", notAFolder, missing, 1},
	} {
		for _, form := range []string{"", "--json", "--usage", "--follow"} {
			if tc.id == noEvents && form == "--follow" {
				continue // a follower takes a missing events file as one not written yet
			}
			t.Run(tc.name+form, func(t *testing.T) {
				t.Setenv("HRN_HOME", tc.store)
				args := []string{tc.id}
				if form != "" {
					args = []string{form, tc.id}
				}
				var code int
				_, err := captureStdout(t, func() (err error) {
					code, err = cmdShow(args)
					return err
				})
				if code != tc.want || (err == nil) != (tc.want == 0) {
					t.Errorf("exit %d, %v; want %d", code, err, tc.want)
				}
			})
		}
	}
	if code, err := cmdShow([]string{"--no-such-flag", missing}); code != 1 || err == nil {
		t.Errorf("a bad flag: exit %d, %v; want 1", code, err)
	}
}

func TestShowReportsAnUnreadableRunsFolder(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	if err := os.Mkdir(runlog.Root(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(runlog.Root(), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(runlog.Root(), 0o700) })
	if canList(runlog.Root()) {
		t.Skip("this system or user can read the folder anyway")
	}
	if code, err := cmdShow([]string{"20270101-000000-aaaaaa"}); code != 1 || err == nil {
		t.Errorf("exit %d, %v; want 1", code, err)
	}
}
