package update

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

const (
	noticeEvery   = 24 * time.Hour
	noticeTimeout = 2 * time.Second
	noticeFile    = "update-check.json"
)

// Notice says when a newer release than Current exists, asking GitHub at most once a day.
type Notice struct {
	Home    string // HRN_HOME, where the last answer is kept
	Current string // agent.Version, 0.4.0
	Latest  func(ctx context.Context) (string, error)
	Now     func() time.Time
}

type noticeCache struct {
	Checked time.Time `json:"checked"`
	Latest  string    `json:"latest,omitempty"`
}

// Line is empty when there is nothing to say; a failed check is not worth an error.
func (n Notice) Line(ctx context.Context) string {
	if n.Now == nil {
		n.Now = time.Now
	}
	if n.Latest == nil {
		n.Latest = ReleaseSource{}.LatestTag
	}
	path := filepath.Join(n.Home, noticeFile)
	var c noticeCache
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &c)
	}
	if age := n.Now().Sub(c.Checked); age < 0 || age >= noticeEvery {
		// Written before asking: without it, a failure or a read-only folder would mean a request every time.
		c.Checked = n.Now()
		if writeNotice(path, c) {
			ctx, cancel := context.WithTimeout(ctx, noticeTimeout)
			defer cancel()
			if tag, err := n.Latest(ctx); err == nil {
				c.Latest = tag
				writeNotice(path, c)
			}
		}
	}
	if !newerRelease(c.Latest, n.Current) {
		return ""
	}
	return fmt.Sprintf("hrn %s is available (this is %s): run hrn update", c.Latest, n.Current)
}

func writeNotice(path string, c noticeCache) bool {
	data, err := json.Marshal(c)
	if err != nil || os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return false
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".update-check-*")
	if err != nil {
		return false
	}
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err != nil || cerr != nil || os.Rename(tmp.Name(), path) != nil {
		os.Remove(tmp.Name())
		return false
	}
	return true
}

var releaseRE = regexp.MustCompile(`^([0-9]{1,9})\.([0-9]{1,9})\.([0-9]{1,9})$`)

// newerRelease takes plain vX.Y.Z tags only, so nothing else from the network is ever printed.
func newerRelease(tag, current string) bool {
	if len(tag) < 2 || tag[0] != 'v' {
		return false
	}
	a, b := releaseRE.FindStringSubmatch(tag[1:]), releaseRE.FindStringSubmatch(current)
	if a == nil || b == nil {
		return false
	}
	for i := 1; i < len(a); i++ {
		x, _ := strconv.Atoi(a[i])
		y, _ := strconv.Atoi(b[i])
		if x != y {
			return x > y
		}
	}
	return false
}
