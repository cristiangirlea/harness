package batch

import (
	"os"
	"syscall"
	"testing"
)

func TestExchangePublishOutlastsWindowsHolds(t *testing.T) {
	t.Run("sharing violation", func(t *testing.T) { exchangeOutlasts(t, errSharingViolation) })
	t.Run("lock violation", func(t *testing.T) { exchangeOutlasts(t, errLockViolation) })
}

// A scanner reads a journal without letting others replace it; the hold here is real, not made up.
func TestExchangePublishOutlastsAReaderThatForbidsReplacing(t *testing.T) {
	f := startSynthetic(t, true)
	before := partials(t, f)
	path, err := syscall.UTF16PtrFromString(f.path())
	if err != nil {
		t.Fatal(err)
	}
	held, err := syscall.CreateFile(path, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	open := true
	release := func() {
		if open {
			open = false
			syscall.CloseHandle(held)
		}
	}
	t.Cleanup(release)
	rename := saveRename
	t.Cleanup(func() { saveRename = rename })
	var refused error
	saveRename = func(root *os.Root, old, new string) error {
		err := rename(root, old, new)
		if err != nil && refused == nil {
			refused = err
			release()
		}
		return err
	}
	if v := f.must(t, f.approved(0, "investigate", proposal)); v.Seq != 1 || v.Repeated {
		t.Fatalf("event %+v; want the first, published once", v)
	}
	if refused == nil || !renameBusy(refused) {
		t.Errorf("the held journal gave %v; want a refusal that counts as busy", refused)
	}
	if left := partials(t, f, before...); len(left) != 0 {
		t.Errorf("partial files left: %v", left)
	}
}
