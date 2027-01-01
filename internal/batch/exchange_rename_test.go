package batch

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// briefHold makes the rename that publishes a journal fail with busy until 350ms of retries have passed.
func briefHold(t *testing.T, busy error) (waited *time.Duration, refused *int) {
	t.Helper()
	rename, sleep := saveRename, saveSleep
	t.Cleanup(func() { saveRename, saveSleep = rename, sleep })
	waited, refused = new(time.Duration), new(int)
	saveSleep = func(d time.Duration) { *waited += d }
	saveRename = func(root *os.Root, old, new string) error {
		if *waited < 350*time.Millisecond {
			*refused++
			return &os.LinkError{Op: "renameat", Old: old, New: new, Err: busy}
		}
		// The real rename waits for real, so a scanner on this machine cannot fail the test.
		saveSleep = sleep
		return rename(root, old, new)
	}
	return waited, refused
}

// partials leaves out those known before: another program can keep a start's partial from being removed.
func partials(t *testing.T, f *syntheticExchange, before ...string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(f.path()))
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".partial") && !slices.Contains(before, e.Name()) {
			left = append(left, e.Name())
		}
	}
	return left
}

func exchangeOutlasts(t *testing.T, busy error) {
	f := startSynthetic(t, true)
	before := partials(t, f)
	waited, refused := briefHold(t, busy)
	if v := f.must(t, f.approved(0, "investigate", proposal)); v.Seq != 1 || v.Repeated {
		t.Fatalf("event %+v; want the first, published once", v)
	}
	if *refused == 0 || *waited < 350*time.Millisecond {
		t.Errorf("refused %d times, waited %v; want the hold outlasted", *refused, *waited)
	}
	if left := partials(t, f, before...); len(left) != 0 {
		t.Errorf("partial files left: %v", left)
	}
}

func TestExchangePublishOutlastsABriefHold(t *testing.T) { exchangeOutlasts(t, os.ErrPermission) }

func TestExchangePublishGivesUpAfterItsBudgetAndKeepsTheJournal(t *testing.T) {
	f := startSynthetic(t, true)
	rename, sleep := saveRename, saveSleep
	t.Cleanup(func() { saveRename, saveSleep = rename, sleep })
	var waited time.Duration
	saveSleep = func(d time.Duration) { waited += d }
	saveRename = func(_ *os.Root, old, new string) error {
		return &os.LinkError{Op: "renameat", Old: old, New: new, Err: os.ErrPermission}
	}
	req := f.approved(0, "investigate", proposal)
	f.refuse(t, req)
	if waited != 2*time.Second {
		t.Errorf("waited %v; want the 2s budget", waited)
	}
	saveRename, saveSleep = rename, sleep
	if v := f.must(t, req); v.Seq != 1 || v.Repeated {
		t.Errorf("event %+v; want the journal as it was before the refused publish", v)
	}
}

func TestExchangePublishDoesNotRetryOtherErrors(t *testing.T) {
	f := startSynthetic(t, true)
	rename, sleep := saveRename, saveSleep
	t.Cleanup(func() { saveRename, saveSleep = rename, sleep })
	calls := 0
	saveSleep = func(time.Duration) { t.Error("slept before giving up") }
	saveRename = func(*os.Root, string, string) error { calls++; return os.ErrInvalid }
	f.refuse(t, f.approved(0, "investigate", proposal))
	if calls != 1 {
		t.Errorf("tried %d times; want once", calls)
	}
}
