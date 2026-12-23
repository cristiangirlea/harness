package batch

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/cristiangirlea/harness/internal/agent"
)

// This backend is never registered. Its entire view is one value, with no tool or file handles.
type pairWorker struct{}

type fixtureInput struct {
	Source  string
	Propose string
	Offer   string
	Own     *fixtureAnswer
	Peer    json.RawMessage `json:"peer,omitempty"`
}

type fixtureAnswer struct {
	Source   string
	Proposal string
	Advice   string
	Decision string
}

const fixtureSchema = `{"type":"object","required":["Source","Proposal","Advice","Decision"],"properties":{"Source":{"type":"string"},"Proposal":{"type":"string"},"Advice":{"type":"string"},"Decision":{"enum":["","adopted","declined"]}}}`

func (pairWorker) Name() string            { return "fixture" }
func (pairWorker) Detect() (string, error) { return "builtin", nil }

func (pairWorker) Run(_ context.Context, t agent.Task, _ func(agent.Event)) agent.Result {
	var in fixtureInput
	if json.NewDecoder(strings.NewReader(t.Prompt)).Decode(&in) != nil {
		return agent.Result{Status: agent.StatusError}
	}
	a := fixtureAnswer{Source: in.Source, Proposal: in.Propose}
	if in.Own == nil {
		if in.Offer != "" {
			a.Advice = "Retain " + in.Offer
		}
	} else {
		a = *in.Own
		var notes []exchangeNote
		if len(in.Peer) > 0 {
			if json.Unmarshal(in.Peer, &notes) != nil || len(notes) != 1 {
				return agent.Result{Status: agent.StatusError}
			}
			a.Decision = "declined"
			// Advice can only retain a format already present in this worker's own file.
			for _, format := range a.Source {
				if notes[0].Finding.Summary == "Retain "+string(format) && !strings.ContainsRune(a.Proposal, format) {
					a.Proposal += string(format)
					a.Decision = "adopted"
				}
			}
		}
	}
	data, _ := json.Marshal(a)
	return agent.Result{Status: agent.StatusOK, Turns: 1, Final: string(data)}
}

func runFixture(ctx context.Context, in fixtureInput) (fixtureAnswer, error) {
	raw, _ := json.Marshal(in)
	task := agent.Task{Prompt: string(raw), NoCommit: true, Options: agent.Options{Mode: agent.ModeReadOnly, NoSwitch: true, MaxTurns: 1}, OutputSchema: json.RawMessage(fixtureSchema)}
	r := agent.Run(ctx, pairWorker{}, task, func(agent.Event) {})
	var a fixtureAnswer
	if r.Status != agent.StatusOK || json.Unmarshal(r.Answer, &a) != nil || !formats(a.Source) || !formats(a.Proposal) {
		return fixtureAnswer{}, errSubmission
	}
	return a, ctx.Err()
}

func formats(s string) bool {
	if len(s) == 0 || len(s) > 26 {
		return false
	}
	for i, r := range s {
		if r < 'A' || r > 'Z' || strings.ContainsRune(s[:i], r) {
			return false
		}
	}
	return true
}

func suggestion(task pairTask, summary string) []byte {
	data, _ := json.Marshal(exchangeSubmission{Version: 1, ID: "format", Kind: "suggestion", Summary: summary, Anchor: task.Path, Evidence: []string{"source"}})
	return data
}

func response(seq int, decision string) []byte {
	reason := "No local format to retain"
	if decision == "adopted" {
		reason = "Retained an existing local format"
	}
	data, _ := json.Marshal(exchangeSubmission{Version: 1, ID: "decision", Suggestion: seq, Decision: decision, Reason: reason})
	return data
}

func fixtureExchange(g pairGroup, scope exchangeScope, current func() exchangeAccess) exchange {
	x := exchange{scope: scope, current: current}
	approved := map[exchangeMember]map[string][]byte{}
	for _, m := range scope.Members {
		approved[m] = map[string][]byte{}
	}
	seq := 0
	for i, t := range g.Batch.Tasks {
		if !g.Sharing || t.Offer == "" {
			continue
		}
		seq++
		recipient := scope.Members[1-i]
		data := suggestion(t, "Retain "+t.Offer)
		approved[scope.Members[i]][digest(data)] = data
		for _, decision := range []string{"adopted", "declined"} {
			data := response(seq, decision)
			approved[recipient][digest(data)] = data
		}
	}
	x.lookup = func(s exchangeScope, m exchangeMember, phase, hash string) []byte {
		if s != scope {
			return nil
		}
		data := approved[m][hash]
		if phase != "investigate" && phase != "respond" {
			return nil
		}
		if _, err := parseSubmission(data, phase == "respond"); err != nil {
			return nil
		}
		return data
	}
	x.evidence = func(s exchangeScope, m exchangeMember, phase, hash, ref string) string {
		if ref == "source" && phase == "investigate" && x.lookup(s, m, phase, hash) != nil {
			return scope.Base
		}
		return ""
	}
	return x
}
