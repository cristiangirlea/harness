package batch

import (
	"bytes"
	"encoding/json"
	"slices"
	"time"

	"github.com/cristiangirlea/harness/internal/owner"
)

type exchangeMember struct {
	Task       string `json:"task,omitempty"`
	Run        string `json:"run,omitempty"`
	Backend    string `json:"backend,omitempty"`
	Generation int    `json:"generation,omitempty"`
}

type exchangeScope struct {
	Batch    string            `json:"batch,omitempty"`
	Owner    string            `json:"owner,omitempty"`
	Repo     string            `json:"repo,omitempty"`
	Base     string            `json:"base,omitempty"`
	Deadline int64             `json:"deadline,omitempty"`
	Sharing  bool              `json:"sharing,omitempty"`
	Members  [2]exchangeMember `json:"members,omitempty"`
}

type exchangeGrant struct{ Send, Receive, Backend bool }
type exchangeAccess struct {
	Scope  exchangeScope
	Grants [2]exchangeGrant
}

// The supervisor supplies only approved synthetic fixtures, including their evidence,
// keyed by scope, attempt, phase and the digest of the entire submission.
type exchange struct {
	// A live pair must see exactly its last acknowledged event prefix.
	committed *[]exchangeEvent
	scope     exchangeScope
	current   func() exchangeAccess
	lookup    func(exchangeScope, exchangeMember, string, string) []byte
	evidence  func(scope exchangeScope, actor exchangeMember, phase, submissionDigest, ref string) string
	now       func() time.Time
}

type exchangeRequest struct {
	action   string
	actor    exchangeMember
	data     []byte
	snapshot string
}

type exchangeResult struct {
	Seq         int
	Repeated    bool
	Input       []byte
	Snapshot    string
	Omitted     int
	Suggestions map[int]string
	Reports     map[int]exchangeSubmission
}

// A record references data by digest. Free text and peer input never enter the journal.
type exchangeEvent struct {
	Seq        int            `json:"seq,omitempty"`
	Action     string         `json:"action,omitempty"`
	Actor      exchangeMember `json:"actor,omitempty"`
	ID         string         `json:"id,omitempty"`
	Kind       string         `json:"kind,omitempty"`
	Hash       string         `json:"hash,omitempty"`
	Suggestion int            `json:"suggestion,omitempty"`
	Decision   string         `json:"decision,omitempty"`
	Snapshot   string         `json:"snapshot,omitempty"`
}

type exchangeNote struct {
	Seq     int                `json:"seq,omitempty"`
	Source  exchangeMember     `json:"source,omitempty"`
	Target  string             `json:"target,omitempty"`
	Status  string             `json:"status,omitempty"`
	Finding exchangeSubmission `json:"finding,omitempty"`
}

type peerSnapshot struct {
	input              []byte
	hash               string
	included           []int
	omitted, delivered int
}

type exchangeState struct {
	events      []exchangeEvent
	notes       [2][]exchangeNote
	frozen      [2]peerSnapshot
	sealed      bool
	suggestions map[int]string
	reports     map[int]exchangeSubmission
}

func (s exchangeScope) valid() bool {
	if s.Owner != owner.Local() || !exchangeID.MatchString(s.Batch) || !exchangeID.MatchString(s.Repo) || !fullObjectID.MatchString(s.Base) || s.Deadline <= 0 {
		return false
	}
	for _, m := range s.Members {
		if !exchangeID.MatchString(m.Task) || !exchangeID.MatchString(m.Run) || !exchangeID.MatchString(m.Backend) || m.Generation < 1 {
			return false
		}
	}
	return s.Members[0].Task != s.Members[1].Task && s.Members[0].Run != s.Members[1].Run
}

func (x exchange) stopped() string {
	now := time.Now
	if x.now != nil {
		now = x.now
	}
	if now().Unix() >= x.scope.Deadline {
		return "expired"
	}
	if x.current == nil {
		return "revoked"
	}
	a := x.current()
	if a.Scope != x.scope {
		return "superseded"
	}
	for _, g := range a.Grants {
		if !g.Send || !g.Receive || !g.Backend {
			return "revoked"
		}
	}
	return ""
}

func (x exchange) approved(e exchangeEvent) []byte {
	if !x.scope.Sharing || x.lookup == nil || e.Hash == "" {
		return nil
	}
	raw := x.lookup(x.scope, e.Actor, e.Action, e.Hash)
	if len(raw) == 0 || len(raw) > maxSubmission || digest(raw) != e.Hash {
		return nil
	}
	return raw
}

func freezeNotes(s exchangeScope, notes []exchangeNote, target int) peerSnapshot {
	var p peerSnapshot
	var selected []exchangeNote
	for _, n := range notes {
		next := append(selected, n)
		data, _ := json.Marshal(next)
		if len(data) > maxPeerInput {
			p.omitted++
			continue
		}
		selected = next
		p.input = data
		p.included = append(p.included, n.Seq)
	}
	// A receipt for an empty or identical set is still bound to its destination.
	binding, _ := json.Marshal([]any{exchangeVersion, s, target, p.omitted, json.RawMessage(p.input)})
	p.hash = digest(binding)
	return p
}

func (s *exchangeState) seal(scope exchangeScope) string {
	var hashes [2]string
	for i := range s.frozen {
		s.frozen[i] = freezeNotes(scope, s.notes[i], i)
		hashes[i] = s.frozen[i].hash
	}
	s.sealed = true
	return digest([]byte(hashes[0] + hashes[1]))
}

func (s *exchangeState) step(x exchange, r exchangeRequest) (exchangeResult, error) {
	var result exchangeResult
	scope := x.scope
	i := slices.Index(scope.Members[:], r.actor)
	e := exchangeEvent{Seq: len(s.events) + 1, Action: r.action, Actor: r.actor, Snapshot: r.snapshot}
	if r.action != "respond" && r.snapshot != "" {
		return result, errSubmission
	}
	switch r.action {
	case "freeze":
		if r.actor != (exchangeMember{}) || len(r.data) != 0 {
			return result, errSubmission
		}
		if s.sealed {
			for _, old := range s.events {
				if old.Action == "freeze" {
					return exchangeResult{Seq: old.Seq, Repeated: true}, nil
				}
			}
			return result, errExchange
		}
		e.Snapshot = s.seal(scope)
	case "deliver":
		if !s.sealed || i < 0 || len(r.data) != 0 {
			return result, errSubmission
		}
		p := &s.frozen[i]
		result.Input, result.Snapshot, result.Omitted = bytes.Clone(p.input), p.hash, p.omitted
		if p.delivered != 0 {
			result.Seq, result.Repeated = p.delivered, true
			return result, nil
		}
		p.delivered, e.Snapshot = e.Seq, p.hash
		for _, id := range p.included {
			if s.events[id-1].Kind == "suggestion" {
				s.suggestions[id] = "unresolved"
			}
		}
	case "investigate", "implement", "respond":
		if i < 0 || !scope.Sharing || len(r.data) > maxSubmission {
			return result, errSubmission
		}
		message, err := parseSubmission(r.data, r.action == "respond")
		if err != nil {
			return result, err
		}
		e.ID, e.Hash, e.Kind = digest([]byte(message.ID)), digest(r.data), message.Kind
		e.Decision, e.Suggestion = message.Decision, message.Suggestion
		if !bytes.Equal(x.approved(e), r.data) {
			return result, errSubmission
		}
		for _, ref := range message.Evidence {
			if x.evidence == nil || x.evidence(scope, r.actor, r.action, e.Hash, ref) != scope.Base {
				return result, errSubmission
			}
		}
		count := 0
		for _, old := range s.events {
			if old.Actor != r.actor || old.ID == "" || (old.Action == "investigate") != (r.action == "investigate") {
				continue
			}
			if old.ID == e.ID {
				if old.Action != r.action || old.Hash != e.Hash || old.Snapshot != e.Snapshot {
					return result, errSubmission
				}
				return exchangeResult{Seq: old.Seq, Repeated: true}, nil
			}
			if old.Action == r.action {
				count++
			}
		}
		if count >= maxFindings {
			return result, errSubmission
		}
		switch r.action {
		case "investigate":
			if s.sealed {
				return result, errSubmission
			}
			s.notes[1-i] = append(s.notes[1-i], exchangeNote{e.Seq, r.actor, scope.Members[1-i].Task, "advisory", message})
		case "respond":
			p := s.frozen[i]
			if p.delivered == 0 || r.snapshot != p.hash || !slices.Contains(p.included, e.Suggestion) || s.suggestions[e.Suggestion] != "unresolved" {
				return result, errSubmission
			}
			s.suggestions[e.Suggestion] = e.Decision
		case "implement":
			if s.frozen[i].delivered == 0 {
				return result, errSubmission
			}
		}
		s.reports[e.Seq] = message
	default:
		return result, errSubmission
	}
	s.events = append(s.events, e)
	result.Seq = e.Seq
	return result, nil
}

// Recompute every transition and both frozen views without dispatching anything.
func (x exchange) replay(events []exchangeEvent) (*exchangeState, error) {
	s := &exchangeState{suggestions: make(map[int]string), reports: make(map[int]exchangeSubmission)}
	for _, e := range events {
		r := exchangeRequest{action: e.Action, actor: e.Actor}
		if e.Hash != "" {
			r.data = x.approved(e)
		}
		if e.Action == "respond" {
			r.snapshot = e.Snapshot
		}
		got, err := s.step(x, r)
		if err != nil || got.Repeated || s.events[len(s.events)-1] != e {
			return nil, errExchange
		}
	}
	return s, nil
}
