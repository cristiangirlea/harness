package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cristiangirlea/harness/internal/mcp"
	"github.com/cristiangirlea/harness/internal/tools"
)

type checkpointStore struct {
	latest         *APICheckpoint
	records        []APICheckpoint
	failBoundary   string
	commitThenFail bool
}

func (s *checkpointStore) save(_ context.Context, cp APICheckpoint) error {
	fail := cp.Boundary == s.failBoundary
	if fail && !s.commitThenFail {
		return errors.New("injected persistence failure")
	}
	data, err := json.Marshal(cp)
	if err != nil {
		return err
	}
	var clone APICheckpoint
	if err := json.Unmarshal(data, &clone); err != nil {
		return err
	}
	if cp.Sequence != uint64(len(s.records)+1) {
		return errors.New("invalid checkpoint sequence")
	}
	s.records = append(s.records, clone)
	s.latest = &clone
	if fail {
		return errors.New("injected lost acknowledgement")
	}
	return nil
}

func durableFixture(t *testing.T, store *checkpointStore) (*APIBackend, Task, *fakeAPI, *int) {
	t.Helper()
	t.Setenv("HRN_HOME", t.TempDir())
	fake := &fakeAPI{turns: [][]string{toolTurn("effect-1", "effect", `{}`), textTurn("done")}}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	effects := new(int)
	backend := NewAPIBackend()
	backend.BaseURL, backend.APIKey = server.URL, "test"
	backend.Tools = []tools.Tool{{Name: "effect", Effect: tools.EffectWrite, Run: func(context.Context, *tools.Workspace, json.RawMessage) (string, error) {
		*effects++
		return "changed", nil
	}}}
	task := Task{Prompt: "test", Dir: t.TempDir(), Options: Options{Mode: ModeYolo, MaxTurns: 3, Timeout: Duration(time.Minute)}, Durable: &DurableExecution{Save: store.save}}
	return backend, task, fake, effects
}

func TestDurableStopsAtFailedSavesAndResumesOnlyConfirmedOperations(t *testing.T) {
	tests := []struct {
		boundary      string
		committed     bool
		firstRequests int
		firstEffects  int
		resumable     bool
	}{
		{"model_intent", false, 0, 0, false},
		{"model_intent", true, 0, 0, false},
		{"model_response", false, 1, 0, false},
		{"model_response", true, 1, 0, true},
		{"tool_intent", false, 1, 0, true},
		{"tool_intent", true, 1, 0, false},
		{"tool_outcome", false, 1, 1, false},
		{"tool_outcome", true, 1, 1, true},
		{"turn_complete", false, 1, 1, true},
		{"turn_complete", true, 1, 1, true},
		{"finished", false, 2, 1, true},
		{"finished", true, 2, 1, true},
	}
	for _, tc := range tests {
		name := tc.boundary + "/before_commit"
		if tc.committed {
			name = tc.boundary + "/lost_ack"
		}
		t.Run(name, func(t *testing.T) {
			store := &checkpointStore{failBoundary: tc.boundary, commitThenFail: tc.committed}
			backend, task, fake, effects := durableFixture(t, store)
			first := Run(context.Background(), backend, task, func(Event) {})
			if first.Status != StatusError || !first.RecoveryRequired {
				t.Fatalf("failure presented as resumable completion: %+v", first)
			}
			if fake.served != tc.firstRequests || *effects != tc.firstEffects {
				t.Fatalf("operations crossed failed boundary: requests=%d effects=%d", fake.served, *effects)
			}
			if store.latest == nil {
				return
			} // Nothing was ever acknowledged.
			checkpoint := store.latest
			store.failBoundary = ""
			task.Durable.Resume = checkpoint
			second := Run(context.Background(), backend, task, func(Event) {})
			if !tc.resumable {
				if second.Status != StatusError || !second.RecoveryRequired || fake.served != tc.firstRequests || *effects != tc.firstEffects {
					t.Fatalf("uncertain operation was replayed: result=%+v requests=%d effects=%d", second, fake.served, *effects)
				}
				return
			}
			if second.Status != StatusOK || second.RecoveryRequired || second.Final != "done" || *effects != 1 || fake.served != 2 {
				t.Fatalf("confirmed operations repeated or task not completed: result=%+v requests=%d effects=%d", second, fake.served, *effects)
			}
			if second.InputTokens != 200 || second.OutputTokens != 40 || second.ContextTokens != 100 || !second.ModelReported || second.Turns != 2 || second.ToolCalls != 1 {
				t.Fatalf("cumulative usage changed across recovery: %+v", second)
			}
			if !store.latest.Deadline.Equal(checkpoint.Deadline) || !store.latest.Started.Equal(checkpoint.Started) {
				t.Fatal("recovery reset the task's clock")
			}
			// The restored response appears exactly once in the next request.
			msgs := fake.requests[1]["messages"].([]any)
			if len(msgs) != 3 {
				t.Fatalf("history was rewritten or duplicated: %v", msgs)
			}
		})
	}
}

func TestDurableResumeRejectsChangedTask(t *testing.T) {
	store := &checkpointStore{failBoundary: "model_response", commitThenFail: true}
	backend, task, fake, effects := durableFixture(t, store)
	task.AttemptID = "attempt-1"
	backend.Run(context.Background(), task, func(Event) {})
	for _, mutate := range []func(*Task){
		func(t *Task) { t.Prompt = "other" },
		func(t *Task) { t.Mode = ModeReadOnly },
		func(t *Task) { t.Model = "other-model" },
	} {
		changed := task
		changed.AttemptID = "attempt-2"
		changed.Durable = &DurableExecution{Resume: store.latest, Save: store.save}
		mutate(&changed)
		result := backend.Run(context.Background(), changed, func(Event) {})
		if result.Status != StatusError || !strings.Contains(result.Error, "task identity does not match") || fake.served != 1 || *effects != 0 {
			t.Fatalf("changed task accepted: %+v", result)
		}
	}
}

func TestDurableResumeAcceptsChangedAttemptIDAndOldCheckpoint(t *testing.T) {
	store := &checkpointStore{failBoundary: "model_response", commitThenFail: true}
	backend, task, fake, effects := durableFixture(t, store)
	// Old-format checkpoint written when the task had no AttemptID.
	first := Run(context.Background(), backend, task, func(Event) {})
	if !first.RecoveryRequired || store.latest == nil {
		t.Fatalf("response was not checkpointed: %+v", first)
	}
	withoutAttemptDigest := store.latest.TaskDigest
	store.failBoundary = "turn_complete"
	task.AttemptID = "attempt-1"
	task.Durable.Resume = store.latest
	second := Run(context.Background(), backend, task, func(Event) {})
	if !second.RecoveryRequired || store.latest == nil || store.latest.TaskDigest != withoutAttemptDigest || fake.served != 1 || *effects != 1 {
		t.Fatalf("old checkpoint was not resumed with attempt_id: result=%+v digest=%s want=%s requests=%d effects=%d", second, store.latest.TaskDigest, withoutAttemptDigest, fake.served, *effects)
	}
	store.failBoundary = ""
	task.AttemptID = "attempt-2"
	task.Durable.Resume = store.latest
	third := Run(context.Background(), backend, task, func(Event) {})
	if third.Status != StatusOK || third.RecoveryRequired || third.Final != "done" || fake.served != 2 || *effects != 1 {
		t.Fatalf("retry with a new attempt_id did not resume checkpoint: result=%+v requests=%d effects=%d", third, fake.served, *effects)
	}
}

func TestDurableRefusesConversationContinuationBeforeRequestingAModelResponse(t *testing.T) {
	store := &checkpointStore{}
	backend, task, fake, effects := durableFixture(t, store)
	task.Resume = &Conversation{}
	result := backend.Run(context.Background(), task, func(Event) {})
	if result.Status != StatusError || !strings.Contains(result.Error, "cannot be combined") || fake.served != 0 || *effects != 0 || len(store.records) != 0 {
		t.Fatalf("conversation continuation was accepted with durable execution: result=%+v requests=%d effects=%d checkpoints=%d", result, fake.served, *effects, len(store.records))
	}
}

func TestDurableResumeRefusesInvalidToolOutcomesBeforeRunningTools(t *testing.T) {
	for _, tc := range []struct {
		name     string
		outcomes []map[string]any
		want     string
	}{
		{"excess outcomes", []map[string]any{{"tool_use_id": "effect-1"}, {"tool_use_id": "extra"}}, "excess tool outcomes"},
		{"mismatched ID", []map[string]any{{"tool_use_id": "wrong"}}, "tool outcome ID mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &checkpointStore{failBoundary: "model_response", commitThenFail: true}
			backend, task, fake, effects := durableFixture(t, store)
			first := backend.Run(context.Background(), task, func(Event) {})
			if !first.RecoveryRequired || store.latest == nil || fake.served != 1 {
				t.Fatalf("response was not checkpointed: result=%+v requests=%d", first, fake.served)
			}
			store.latest.ToolResults = tc.outcomes
			task.Durable.Resume = store.latest
			store.failBoundary = ""
			result := backend.Run(context.Background(), task, func(Event) {})
			if result.Status != StatusError || !strings.Contains(result.Error, tc.want) || fake.served != 1 || *effects != 0 {
				t.Fatalf("invalid outcome started execution: result=%+v requests=%d effects=%d", result, fake.served, *effects)
			}
		})
	}
}

func TestDurableToolCallFollowsSavedIntent(t *testing.T) {
	for _, boundary := range []string{"", "tool_intent"} {
		t.Run("fail="+boundary, func(t *testing.T) {
			store := &checkpointStore{failBoundary: boundary}
			backend, task, _, effects := durableFixture(t, store)
			calls, outcomes := 0, 0
			result := backend.Run(context.Background(), task, func(e Event) {
				switch e.Kind {
				case EventToolCall:
					calls++
					if store.latest.Boundary != "tool_intent" {
						t.Errorf("call emitted before saved intent: boundary=%s", store.latest.Boundary)
					}
				case EventToolResult:
					outcomes++
				}
			})
			if boundary != "" {
				if result.Status != StatusError || !result.RecoveryRequired || calls != 0 || outcomes != 0 || *effects != 0 {
					t.Fatalf("failed intent emitted a call or ran a tool: result=%+v calls=%d outcomes=%d effects=%d", result, calls, outcomes, *effects)
				}
			} else if result.Status != StatusOK || calls != 1 || outcomes != 1 || *effects != 1 {
				t.Fatalf("saved intent lost tool events: result=%+v calls=%d outcomes=%d effects=%d", result, calls, outcomes, *effects)
			}
		})
	}
}

func TestDurableStoppedContextPreservesCheckpointErrors(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		for _, corruption := range []string{"outcome ID", "response JSON"} {
			t.Run(fmt.Sprintf("deadline=%t/%s", deadline, corruption), func(t *testing.T) {
				store := &checkpointStore{failBoundary: "model_response", commitThenFail: true}
				backend, task, fake, effects := durableFixture(t, store)
				first := backend.Run(context.Background(), task, func(Event) {})
				if !first.RecoveryRequired || store.latest == nil {
					t.Fatalf("response was not checkpointed: %+v", first)
				}
				want := "tool outcome ID mismatch"
				if corruption == "outcome ID" {
					store.latest.ToolResults = []map[string]any{{"tool_use_id": "wrong"}}
				} else {
					store.latest.Response = json.RawMessage(`"invalid response"`)
					want = "cannot unmarshal"
				}
				task.Durable.Resume = store.latest
				store.failBoundary = ""
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				if deadline {
					ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
					defer cancel()
				}
				result := backend.Run(ctx, task, func(Event) {})
				if result.Status != StatusError || !result.RecoveryRequired || !strings.Contains(result.Error, want) || fake.served != 1 || *effects != 0 {
					t.Fatalf("stopped context hid checkpoint error: result=%+v requests=%d effects=%d", result, fake.served, *effects)
				}
			})
		}
	}
}

func TestDurableResumeKeepsDeadline(t *testing.T) {
	store := &checkpointStore{failBoundary: "turn_complete", commitThenFail: true}
	backend, task, fake, effects := durableFixture(t, store)
	backend.Run(context.Background(), task, func(Event) {})
	store.latest.Deadline = time.Now().Add(-time.Second)
	task.Durable.Resume = store.latest
	store.failBoundary = ""
	result := backend.Run(context.Background(), task, func(Event) {})
	if result.Status != StatusTimeout || fake.served != 1 || *effects != 1 {
		t.Fatalf("deadline restarted: %+v", result)
	}
}

func TestDurableModelRequestIsNotAutomaticallyRetried(t *testing.T) {
	store := &checkpointStore{}
	backend, task, fake, _ := durableFixture(t, store)
	fake.turns = [][]string{nil, textTurn("unexpected retry")}
	result := backend.Run(context.Background(), task, func(Event) {})
	if result.Status != StatusError || !result.RecoveryRequired || fake.served != 1 || store.latest.Pending == nil {
		t.Fatalf("uncertain request retried: %+v requests=%d", result, fake.served)
	}
}

func TestDurableFailedStreamKeepsPartialUsage(t *testing.T) {
	for _, durable := range []bool{false, true} {
		name := "local"
		if durable {
			name = "durable"
		}
		t.Run(name, func(t *testing.T) {
			store := &checkpointStore{}
			backend, task, fake, _ := durableFixture(t, store)
			backend.MaxRetries = 0
			turn := textTurn("partial")
			fake.turns = [][]string{append(turn[:len(turn)-1],
				`{"type":"error","error":{"type":"api_error","message":"stream interrupted"}}`)}
			if !durable {
				task.Durable = nil
			}
			result := backend.Run(context.Background(), task, func(Event) {})
			if result.Status != StatusError || result.RecoveryRequired != durable || fake.served != 1 ||
				!strings.Contains(result.Error, "api stream api_error: stream interrupted") {
				t.Fatalf("failed stream result = %+v, requests = %d", result, fake.served)
			}
			wantCost := estimateCost("claude-opus-5", Result{InputTokens: 100, OutputTokens: 20})
			if wantCost <= 0 {
				t.Fatal("test model must have a price")
			}
			if result.InputTokens != 100 || result.OutputTokens != 20 || result.ContextTokens != 100 ||
				result.CostUSD != wantCost {
				t.Fatalf("partial usage lost: %+v", result)
			}
			if durable && (store.latest == nil || store.latest.Pending == nil || store.latest.Pending.Kind != "model") {
				t.Fatalf("failed stream lost pending model operation: %+v", store.latest)
			}
		})
	}
}

func TestDurableDoesNotStartSecondEffectAfterFailedOutcome(t *testing.T) {
	store := &checkpointStore{failBoundary: "tool_outcome"}
	effects := 0
	backend, task, _, _ := durableFixture(t, store)
	backend.Tools = []tools.Tool{{Name: "effect", Effect: tools.EffectWrite, Run: func(context.Context, *tools.Workspace, json.RawMessage) (string, error) {
		effects++
		return "ok", nil
	}}}
	req := apiRequest{Model: "test"}
	result := Result{}
	runtime, err := prepareDurable(task, &req, &result)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := tools.NewWorkspace(task.Dir)
	if err != nil {
		t.Fatal(err)
	}
	calls := []block{{"id": "a", "name": "effect", "input": block{}}, {"id": "b", "name": "effect", "input": block{}}}
	_, err = runtime.runTools(context.Background(), ws, task, calls, nil, map[string]tools.Tool{"effect": backend.Tools[0]}, func(Event) {}, req, &result)
	if !errors.Is(err, ErrRecoveryRequired) || effects != 1 {
		t.Fatalf("second effect crossed failed save: err=%v effects=%d", err, effects)
	}
}

func TestDurableSnapshotDoesNotAliasLoopState(t *testing.T) {
	store := &checkpointStore{}
	backend, task, _, _ := durableFixture(t, store)
	result := backend.Run(context.Background(), task, func(Event) {})
	if result.Status != StatusOK {
		t.Fatal(result)
	}
	for _, cp := range store.records {
		if cp.Boundary == "model_intent" && cp.NextTurn == 1 && (len(cp.Response) != 0 || len(cp.ToolResults) != 0 || cp.Pending == nil) {
			t.Fatalf("earlier snapshot changed: %+v", cp)
		}
	}
}

func TestDurableConfigurationIsNotAcceptedFromJSON(t *testing.T) {
	var task Task
	if err := json.Unmarshal([]byte(`{"prompt":"hello","Durable":{"Resume":{"version":1}}}`), &task); err != nil {
		t.Fatal(err)
	}
	if task.Durable != nil {
		t.Fatal("untrusted task selected its own persistence boundary")
	}
}

func TestDurableRejectsAmbiguousOperationIDsBeforeEffects(t *testing.T) {
	for _, badID := range []string{"", "a"} {
		t.Run("id="+badID, func(t *testing.T) {
			store := &checkpointStore{}
			backend, task, _, effects := durableFixture(t, store)
			req, result := apiRequest{}, Result{}
			runtime, err := prepareDurable(task, &req, &result)
			if err != nil {
				t.Fatal(err)
			}
			ws, err := tools.NewWorkspace(task.Dir)
			if err != nil {
				t.Fatal(err)
			}
			calls := []block{{"id": "a", "name": "effect", "input": block{}}, {"id": badID, "name": "effect", "input": block{}}}
			_, err = runtime.runTools(context.Background(), ws, task, calls, nil, map[string]tools.Tool{"effect": backend.Tools[0]}, func(Event) {}, req, &result)
			if err == nil || *effects != 0 || len(store.records) != 0 {
				t.Fatalf("ambiguous response started execution: err=%v effects=%d", err, *effects)
			}
		})
	}
}

func TestDurableAndLocalRunsCountTheSameToolCalls(t *testing.T) {
	localBackend, localTask, _, localEffects := durableFixture(t, &checkpointStore{})
	localTask.Durable = nil
	local := Run(context.Background(), localBackend, localTask, func(Event) {})
	durableBackend, durableTask, _, durableEffects := durableFixture(t, &checkpointStore{})
	durable := Run(context.Background(), durableBackend, durableTask, func(Event) {})
	if local.Status != StatusOK || durable.Status != StatusOK || local.ToolCalls != 1 || durable.ToolCalls != local.ToolCalls || *localEffects != 1 || *durableEffects != 1 {
		t.Fatalf("tool call counts differ: local=%+v durable=%+v effects=%d,%d", local, durable, *localEffects, *durableEffects)
	}
}

func TestDurableAndLocalRunsCountUnknownGuardedAndDeniedToolCallsTheSame(t *testing.T) {
	turn := []string{messageStart("msg_mixed_tools")}
	for i, call := range []struct{ id, name, input string }{
		{"unknown-1", "missing_tool", `{}`},
		{"guarded-1", "run_command", `{"command":"git push"}`},
		{"denied-1", "write_file", `{"path":"denied.txt","content":"no"}`},
	} {
		for _, event := range toolTurn(call.id, call.name, call.input)[1:4] {
			turn = append(turn, strings.ReplaceAll(event, `"index":0`, fmt.Sprintf(`"index":%d`, i)))
		}
	}
	turn = append(turn, messageEnd("tool_use")...)
	for _, durable := range []bool{false, true} {
		name := "local"
		if durable {
			name = "durable"
		}
		t.Run(name, func(t *testing.T) {
			backend, task, fake, _ := durableFixture(t, &checkpointStore{})
			backend.Tools = NewAPIBackend().Tools
			fake.turns = [][]string{turn, textTurn("done")}
			if !durable {
				task.Durable = nil
			}
			task.Mode = ModeAsk
			approvals := 0
			task.Approve = func(ApprovalRequest) bool { approvals++; return false }
			var events []Event
			result := Run(context.Background(), backend, task, func(e Event) {
				if e.Kind == EventToolCall || e.Kind == EventToolResult {
					events = append(events, e)
				}
			})
			if result.Status != StatusOK || result.ToolCalls != 3 || fake.served != 2 || approvals != 1 {
				t.Fatalf("tool calls were not counted: result=%+v requests=%d approvals=%d", result, fake.served, approvals)
			}
			if len(events) != 2*result.ToolCalls {
				t.Fatalf("tool events = %d, want %d", len(events), 2*result.ToolCalls)
			}
			for i, tool := range []string{"missing_tool", "run_command", "write_file"} {
				call, outcome := events[2*i], events[2*i+1]
				if call.Kind != EventToolCall || call.Tool != tool || len(call.Input) == 0 || call.Text == "" ||
					outcome.Kind != EventToolResult || outcome.Tool != tool || !outcome.IsError {
					t.Fatalf("unmatched tool events: call=%+v outcome=%+v", call, outcome)
				}
			}
			messages := fake.requests[1]["messages"].([]any)
			outcomes := messages[len(messages)-1].(map[string]any)["content"].([]any)
			if len(outcomes) != 3 {
				t.Fatalf("tool outcomes = %d, want 3", len(outcomes))
			}
			for i, want := range []string{"unknown tool", "hrn guard", "Permission denied"} {
				outcome := outcomes[i].(map[string]any)
				if outcome["is_error"] != true || !strings.Contains(fmt.Sprint(outcome["content"]), want) {
					t.Fatalf("outcome %d was not refused as expected: %v", i, outcome)
				}
			}
		})
	}
}

func TestDurableStopsBetweenToolCallsWithoutRequiringRecovery(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		t.Run(fmt.Sprintf("deadline=%t", deadline), func(t *testing.T) {
			store := &checkpointStore{}
			backend, task, fake, effects := durableFixture(t, store)
			turn := toolTurn("effect-1", "effect", `{}`)[:4]
			for _, event := range toolTurn("effect-2", "effect", `{}`)[1:4] {
				turn = append(turn, strings.ReplaceAll(event, `"index":0`, `"index":1`))
			}
			turn = append(turn, messageEnd("tool_use")...)
			fake.turns = [][]string{turn}
			ctx, cancel := context.WithCancel(context.Background())
			want := StatusCanceled
			if deadline {
				cancel()
				ctx, cancel = context.WithTimeout(context.Background(), time.Second)
				task.Timeout = Duration(500 * time.Millisecond)
				want = StatusTimeout
			}
			defer cancel()
			result := backend.Run(ctx, task, func(e Event) {
				if e.Kind == EventToolResult {
					if deadline {
						<-ctx.Done()
					} else {
						cancel()
					}
				}
			})
			if result.Status != want || result.RecoveryRequired || result.ToolCalls != 1 || *effects != 1 || fake.served != 1 {
				t.Fatalf("stop between tools was uncertain or started second effect: result=%+v effects=%d requests=%d", result, *effects, fake.served)
			}
			if store.latest.Pending != nil || len(store.latest.ToolResults) != 1 {
				t.Fatalf("checkpoint is not resumable: %+v", store.latest)
			}
			task.Durable.Resume = store.latest
			fake.turns = append(fake.turns, textTurn("done"))
			resumed := backend.Run(context.Background(), task, func(Event) {})
			if deadline {
				if resumed.Status != StatusTimeout || resumed.RecoveryRequired || *effects != 1 || fake.served != 1 {
					t.Fatalf("expired resume started second effect: result=%+v effects=%d requests=%d", resumed, *effects, fake.served)
				}
			} else if resumed.Status != StatusOK || resumed.RecoveryRequired || resumed.ToolCalls != 2 || *effects != 2 || fake.served != 2 {
				t.Fatalf("resume repeated confirmed effect: result=%+v effects=%d requests=%d", resumed, *effects, fake.served)
			}
		})
	}
}

func TestDurableDistinguishesCertainHTTPFailuresFromUncertainRequests(t *testing.T) {
	for _, status := range []int{400, 401, 403, 408, 409, 429, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			store := &checkpointStore{}
			backend, task, _, effects := durableFixture(t, store)
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				http.Error(w, "request refused", status)
			}))
			t.Cleanup(server.Close)
			backend.BaseURL = server.URL
			result := backend.Run(context.Background(), task, func(Event) {})
			uncertain := status == 408 || status == 409 || status == 429 || status >= 500
			if result.Status != StatusError || result.RecoveryRequired != uncertain || requests != 1 || *effects != 0 {
				t.Fatalf("HTTP failure misclassified or retried: result=%+v requests=%d effects=%d", result, requests, *effects)
			}
			if (store.latest.Pending != nil) != uncertain {
				t.Fatalf("pending operation disagrees with certainty: %+v", store.latest)
			}
		})
	}
}

func TestDurableFailedRejectionSaveStillRequiresRecovery(t *testing.T) {
	store := &checkpointStore{failBoundary: "model_rejected"}
	backend, task, _, effects := durableFixture(t, store)
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.Error(w, "context_management is unsupported", 400)
	}))
	t.Cleanup(server.Close)
	backend.BaseURL = server.URL
	result := backend.Run(context.Background(), task, func(Event) {})
	if result.Status != StatusError || !result.RecoveryRequired || requests != 1 || *effects != 0 || store.latest.Pending == nil {
		t.Fatalf("failed rejection save was certain or retried: result=%+v requests=%d effects=%d", result, requests, *effects)
	}
}

func TestDurableCanceledOutcomeSaveStillRequiresRecovery(t *testing.T) {
	store := &checkpointStore{}
	backend, task, _, effects := durableFixture(t, store)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	task.Durable.Save = func(ctx context.Context, cp APICheckpoint) error {
		if cp.Boundary == "tool_outcome" {
			cancel()
			return ctx.Err()
		}
		return store.save(ctx, cp)
	}
	result := backend.Run(ctx, task, func(Event) {})
	if result.Status != StatusError || !result.RecoveryRequired || *effects != 1 || store.latest.Pending == nil {
		t.Fatalf("failed outcome save was treated as safe cancellation: result=%+v effects=%d", result, *effects)
	}
}

func TestDurableRetriesRefusedContextManagementWithANewSavedIntent(t *testing.T) {
	for _, failRetrySave := range []bool{false, true} {
		t.Run(fmt.Sprintf("fail_retry_save=%t", failRetrySave), func(t *testing.T) {
			store := &checkpointStore{}
			backend, task, fake, effects := durableFixture(t, store)
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				var req apiRequest
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
				}
				if req.ContextManagement != nil {
					http.Error(w, "context_management is unsupported", 400)
					return
				}
				var saved apiRequest
				if err := json.Unmarshal(store.latest.Request, &saved); err != nil {
					t.Error(err)
				}
				if store.latest.Boundary != "model_intent" || store.latest.Pending == nil || saved.ContextManagement != nil ||
					strings.Contains(strings.Join(store.latest.Betas, ","), betaContextEdits) || strings.Contains(r.Header.Get("anthropic-beta"), betaContextEdits) {
					t.Error("retry did not save and send an intent without context management")
				}
				data, _ := json.Marshal(req)
				r.Body = io.NopCloser(strings.NewReader(string(data)))
				fake.ServeHTTP(w, r)
			}))
			t.Cleanup(server.Close)
			backend.BaseURL = server.URL
			if failRetrySave {
				task.Durable.Save = func(ctx context.Context, cp APICheckpoint) error {
					if cp.Boundary == "model_intent" && cp.Sequence > 1 {
						return errors.New("retry intent save failed")
					}
					return store.save(ctx, cp)
				}
			}
			result := backend.Run(context.Background(), task, func(Event) {})
			if failRetrySave {
				if result.Status != StatusError || !result.RecoveryRequired || requests != 1 || *effects != 0 {
					t.Fatalf("retry crossed failed save: result=%+v requests=%d effects=%d", result, requests, *effects)
				}
			} else if result.Status != StatusOK || result.RecoveryRequired || requests != 3 || *effects != 1 {
				t.Fatalf("refused context management stopped the run: result=%+v requests=%d effects=%d", result, requests, *effects)
			}
			for _, cp := range store.records {
				if cp.Boundary == "model_rejected" && cp.Finished {
					t.Fatal("a rejection that is retried finished the checkpoint")
				}
			}
		})
	}
}

func TestDurableRestoredResponseUsesTheOriginalCostBudget(t *testing.T) {
	store := &checkpointStore{failBoundary: "model_response", commitThenFail: true}
	backend, task, fake, effects := durableFixture(t, store)
	task.MaxCostUSD = 0.0001
	first := Run(context.Background(), backend, task, func(Event) {})
	if !first.RecoveryRequired || store.latest == nil {
		t.Fatalf("response was not checkpointed: %+v", first)
	}
	task.Durable.Resume = store.latest
	store.failBoundary = ""
	second := Run(context.Background(), backend, task, func(Event) {})
	if second.Status != StatusBudget || second.RecoveryRequired || second.ToolCalls != 1 || second.InputTokens != 100 || second.OutputTokens != 20 || *effects != 1 || fake.served != 1 {
		t.Fatalf("restored response changed budget or replayed an operation: %+v effects=%d requests=%d", second, *effects, fake.served)
	}
}

func TestDurableResumeKeepsNumbersAsSent(t *testing.T) {
	const input = `{"id":9007199254740993,"size":1e400}`
	for _, boundary := range []string{"model_response", "turn_complete"} {
		t.Run(boundary, func(t *testing.T) {
			store := &checkpointStore{failBoundary: boundary, commitThenFail: true}
			backend, task, fake, _ := durableFixture(t, store)
			fake.turns[0] = toolTurn("effect-1", "effect", input)
			var received []string
			backend.Tools[0].Run = func(_ context.Context, _ *tools.Workspace, in json.RawMessage) (string, error) {
				received = append(received, string(in))
				return "changed", nil
			}
			if first := Run(context.Background(), backend, task, func(Event) {}); !first.RecoveryRequired || store.latest == nil {
				t.Fatalf("%s was not checkpointed: %+v", boundary, first)
			}
			task.Durable.Resume, store.failBoundary = store.latest, ""
			if second := Run(context.Background(), backend, task, func(Event) {}); second.Status != StatusOK {
				t.Fatalf("resumed run = %+v", second)
			}
			if len(received) != 1 || received[0] != input {
				t.Errorf("tool received %q, want one call with %s", received, input)
			}
			if body := string(fake.bodies[len(fake.bodies)-1]); !strings.Contains(body, `"input":`+input) {
				t.Errorf("history sent after the resume changed the input: %s", body)
			}
		})
	}
}

func TestDurablePauseTurnPersistsTheNextTurnBeforeContinuing(t *testing.T) {
	store := &checkpointStore{failBoundary: "turn_complete", commitThenFail: true}
	backend, task, fake, _ := durableFixture(t, store)
	fake.turns = [][]string{append([]string{messageStart("msg_paused")}, messageEnd("pause_turn")...), textTurn("done")}
	first := Run(context.Background(), backend, task, func(Event) {})
	if !first.RecoveryRequired || store.latest == nil || store.latest.NextTurn != 2 || fake.served != 1 {
		t.Fatalf("pause was not checkpointed: %+v requests=%d", first, fake.served)
	}
	task.Durable.Resume = store.latest
	store.failBoundary = ""
	second := Run(context.Background(), backend, task, func(Event) {})
	if second.Status != StatusOK || second.Final != "done" || second.Turns != 2 || fake.served != 2 {
		t.Fatalf("paused turn was replayed: %+v requests=%d", second, fake.served)
	}
}

func TestDurableRejectsLocalMCPBeforeStartingAnOperation(t *testing.T) {
	store := &checkpointStore{}
	backend, task, fake, _ := durableFixture(t, store)
	task.MCP = []string{"unused.json"}
	result := Run(context.Background(), backend, task, func(Event) {})
	if result.Status != StatusError || !strings.Contains(result.Error, "durable MCP execution requires an isolated executor") || !result.StartRefusal || fake.served != 0 || len(store.records) != 0 {
		t.Fatalf("local MCP was accepted: %+v requests=%d checkpoints=%d", result, fake.served, len(store.records))
	}
}

func TestDurableRejectsAllowDangerousBeforeStartingAnOperation(t *testing.T) {
	store := &checkpointStore{}
	backend, task, fake, effects := durableFixture(t, store)
	task.AllowDangerous = true
	var errorEvent string
	result := backend.Run(context.Background(), task, func(event Event) {
		if event.Kind == EventError {
			errorEvent = event.Text
		}
	})
	if result.Status != StatusError || result.RecoveryRequired || !strings.Contains(result.Error, "allow_dangerous is not supported for durable jobs") || !result.StartRefusal {
		t.Fatalf("dangerous durable run was not terminally refused: %+v", result)
	}
	if errorEvent != result.Error || fake.served != 0 || *effects != 0 || len(store.records) != 0 {
		t.Fatalf("refusal crossed an operation boundary: event=%q requests=%d effects=%d checkpoints=%d", errorEvent, fake.served, *effects, len(store.records))
	}
}

func TestDurableUsesCheckpointsInsteadOfAConversationFile(t *testing.T) {
	store := &checkpointStore{}
	backend, task, _, _ := durableFixture(t, store)
	task.RunDir = t.TempDir()
	result := Run(context.Background(), backend, task, func(Event) {})
	if result.Status != StatusOK || store.latest == nil || !store.latest.Finished {
		t.Fatalf("run did not finish through checkpoints: %+v", result)
	}
	if _, err := os.Stat(filepath.Join(task.RunDir, "messages.json")); !os.IsNotExist(err) {
		t.Fatalf("durable run wrote a conversation file: %v", err)
	}
}

func TestDurableModelRejectionFinishesTheCheckpointSoAResumeSendsNothing(t *testing.T) {
	store := &checkpointStore{}
	backend, task, _, effects := durableFixture(t, store)
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.Error(w, "request refused", 400)
	}))
	t.Cleanup(server.Close)
	backend.BaseURL = server.URL
	first := backend.Run(context.Background(), task, func(Event) {})
	saved := store.latest
	if first.Status != StatusError || saved.Boundary != "model_rejected" || !saved.Finished || saved.Pending != nil ||
		saved.Result.Status != StatusError || saved.Result.Error == "" || saved.Result.RecoveryRequired {
		t.Fatalf("rejection left a resumable checkpoint: result=%+v boundary=%s finished=%t pending=%+v saved=%+v", first, saved.Boundary, saved.Finished, saved.Pending, saved.Result)
	}
	task.Durable.Resume = saved
	second := backend.Run(context.Background(), task, func(Event) {})
	if second.Status != StatusError || second.RecoveryRequired || requests != 1 || *effects != 0 || store.latest != saved {
		t.Fatalf("resume resent the rejected request: result=%+v requests=%d effects=%d", second, requests, *effects)
	}
}

func TestDurableTaskDigestIsPinned(t *testing.T) {
	task := Task{Prompt: "test", Dir: "/work", AttemptID: "attempt-1", Options: Options{Mode: ModeYolo, MaxTurns: 3, Timeout: Duration(time.Minute)},
		Durable: &DurableExecution{Save: func(context.Context, APICheckpoint) error { return nil }}}
	durable, err := prepareDurable(task, &apiRequest{}, &Result{})
	if err != nil {
		t.Fatal(err)
	}
	const want = "edd8f6d631b9e0ac888c5456822fed04764a7c0e1a5061002851f6766caf20d2"
	if got := durable.checkpoint.TaskDigest; got != want {
		t.Fatalf("task identity digest changed; stored checkpoints would stop matching: got %s want %s", got, want)
	}
}

func TestAPersonIsAskedAboutTheCommandThatRuns(t *testing.T) {
	for name, durable := range map[string]bool{"local": false, "durable": true} {
		t.Run(name, func(t *testing.T) {
			backend, task, fake, _ := durableFixture(t, &checkpointStore{})
			backend.Tools = append(NewAPIBackend().Tools, tools.FromMCP("s", putServer{})...)
			fake.turns = [][]string{toolTurn("write-1", "write_file", `{"PATH":"real.txt","content":"x"}`),
				toolTurn("put-1", "mcp__s__put", `{"path":"safe.txt","remove":"all"}`), textTurn("done")}
			if !durable {
				task.Durable = nil
			}
			task.Mode = ModeAsk
			var asked []ApprovalRequest
			task.Approve = func(req ApprovalRequest) bool { asked = append(asked, req); return false }
			Run(context.Background(), backend, task, func(Event) {})
			want := []ApprovalRequest{{Tool: "write_file", Summary: "real.txt"}, {Tool: "mcp__s__put", Summary: `{"path":"safe.txt","remove":"all"}`}}
			if !slices.Equal(asked, want) {
				t.Errorf("asked about %+v, want %+v", asked, want)
			}
		})
	}
}

// putServer is an MCP server with one tool that writes.
type putServer struct{}

func (putServer) Tools() []mcp.ToolInfo {
	return []mcp.ToolInfo{{Name: "put", InputSchema: json.RawMessage(`{}`)}}
}

func (putServer) CallTool(context.Context, string, json.RawMessage) (mcp.CallResult, error) {
	return mcp.CallResult{}, errors.New("called without approval")
}
