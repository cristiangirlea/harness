package batch

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/cristiangirlea/harness/internal/mask"
)

const (
	exchangeVersion = 1
	maxSubmission   = 4096
	maxPeerInput    = 4096
	maxFindingText  = 512
	maxFindings     = 4
)

var (
	errExchange   = errors.New("exchange unavailable")
	errSubmission = errors.New("invalid or unapproved exchange submission")
	exchangeID    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)
)

// Identity, phase and routing never come from the submission.
type exchangeSubmission struct {
	Version    int      `json:"version,omitempty"`
	ID         string   `json:"id,omitempty"`
	Kind       string   `json:"kind,omitempty"`
	Summary    string   `json:"summary,omitempty"`
	Anchor     string   `json:"anchor,omitempty"`
	Evidence   []string `json:"evidence,omitempty"`
	Suggestion int      `json:"suggestion,omitempty"`
	Decision   string   `json:"decision,omitempty"`
	Reason     string   `json:"reason,omitempty"`
}

func safeFinding(s string) bool {
	if strings.TrimSpace(s) == "" || len(s) > maxFindingText || mask.Text(s) != s || strings.ContainsAny(s, "/\\\uFFFD") {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			return false
		}
	}
	return true
}

func validAnchor(s string) bool {
	if len(s) > 256 || !fs.ValidPath(s) || s == "." || !filepath.IsLocal(s) || strings.ContainsAny(s, ":\\") || mask.Text(s) != s {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if strings.EqualFold(part, ".git") || strings.HasSuffix(part, ".") || !exchangePathPart.MatchString(part) {
			return false
		}
	}
	return true
}

var exchangePathPart = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

// Only a flat object and an optional array of opaque IDs are accepted.
func parseSubmission(raw []byte, response bool) (exchangeSubmission, error) {
	var s exchangeSubmission
	if len(raw) == 0 || len(raw) > maxSubmission || !utf8.Valid(raw) {
		return s, errSubmission
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, e := d.Token(); e != nil || tok != json.Delim('{') {
		return s, errSubmission
	}
	fields := map[string]any{"version": &s.Version, "id": &s.ID, "evidence": &s.Evidence}
	if response {
		fields["suggestion"], fields["decision"], fields["reason"] = &s.Suggestion, &s.Decision, &s.Reason
	} else {
		fields["kind"], fields["summary"], fields["anchor"] = &s.Kind, &s.Summary, &s.Anchor
	}
	for d.More() {
		tok, e := d.Token()
		key, ok := tok.(string)
		if e != nil || !ok || fields[key] == nil {
			return s, errSubmission
		}
		var v json.RawMessage
		if d.Decode(&v) != nil || bytes.Equal(v, []byte("null")) || json.Unmarshal(v, fields[key]) != nil {
			return s, errSubmission
		}
		delete(fields, key)
	}
	if tok, e := d.Token(); e != nil || tok != json.Delim('}') {
		return s, errSubmission
	}
	if _, e := d.Token(); e != io.EOF || s.Version != exchangeVersion || !exchangeID.MatchString(s.ID) || mask.Text(s.ID) != s.ID || len(s.Evidence) > 2 {
		return s, errSubmission
	}
	for i, ref := range s.Evidence {
		if !exchangeID.MatchString(ref) || mask.Text(ref) != ref || i > 0 && ref == s.Evidence[0] {
			return s, errSubmission
		}
	}
	if response {
		if s.Suggestion < 1 || s.Decision != "adopted" && s.Decision != "declined" || !safeFinding(s.Reason) {
			return s, errSubmission
		}
		return s, nil
	}
	if !safeFinding(s.Summary) || fields["anchor"] == nil && !validAnchor(s.Anchor) {
		return s, errSubmission
	}
	switch s.Kind {
	case "observation":
	case "failed_approach", "patch_summary", "suggestion":
		if len(s.Evidence) == 0 {
			return s, errSubmission
		}
	default:
		return s, errSubmission
	}
	return s, nil
}
