package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/cristiangirlea/harness/internal/kernel"
)

func outputInstruction(schema json.RawMessage) string {
	return "\n\nReturn your final answer as one JSON value matching this schema:\n" + string(schema)
}

func extractAnswer(text string) (json.RawMessage, error) {
	if len(text) > maxAnswerBytes {
		return nil, errors.New("final answer exceeds 1 MiB")
	}
	text = strings.Trim(text, " \r\n\t")
	if json.Valid([]byte(text)) {
		return json.RawMessage(text), nil
	}
	const fence = "```"
	var body strings.Builder
	opened, closed := false, false
	for line := range strings.Lines(text) {
		label := strings.TrimSpace(line)
		if !strings.HasPrefix(label, fence) {
			if opened && !closed {
				body.WriteString(line)
			}
			continue
		}
		switch {
		case !opened && strings.EqualFold(strings.TrimSpace(label[len(fence):]), "json"):
			opened = true
		case opened && !closed && label == fence:
			closed = true
		default:
			return nil, errors.New("expected a single fenced JSON block")
		}
	}
	if !closed {
		return nil, errors.New("expected one JSON value or a single fenced JSON block")
	}
	return json.RawMessage(strings.Trim(body.String(), " \t\r\n")), nil
}

// A repair is another turn of the same run, never a new routing decision.
func (s *outputShape) validate(r *Result) string {
	if s == nil || r.Status != StatusOK {
		return ""
	}
	if r.Validation == nil {
		r.Validation = &kernel.OutputValidation{}
	}
	raw, err := extractAnswer(r.Final)
	if err == nil {
		var v any
		v, err = outputJSON(raw)
		if err == nil {
			err = s.check(v)
		}
	}
	if err == nil {
		r.Answer = raw
		r.Validation.Valid = true
		return ""
	}
	r.Validation.Errors = append(r.Validation.Errors, err.Error())
	if len(r.Validation.Errors) > 1 {
		r.Status = StatusInvalidOutput
		r.Error = err.Error()
		return ""
	}
	return "The final JSON answer failed validation: " + err.Error() + ". Correct only the answer. Do not repeat the task or use tools. Return just the corrected JSON."
}

func runForAnswer(ctx context.Context, b Backend, task Task, emit func(Event), s *outputShape) Result {
	if s == nil {
		return b.Run(ctx, task, emit)
	}
	task.Prompt += outputInstruction(task.OutputSchema)
	if api, ok := b.(*APIBackend); ok {
		return api.run(ctx, task, emit, s)
	}
	ctx, cancel := withTimeout(ctx, task)
	defer cancel()
	first := b.Run(ctx, task, emit)
	repair := s.validate(&first)
	if repair == "" {
		return first
	}
	switch {
	case ctx.Err() != nil:
		first.Status, first.Error = stopStatus(ctx), ctx.Err().Error()
		return first
	case task.MaxTurns > 0 && first.Turns >= task.MaxTurns:
		first.Status, first.Error = StatusMaxTurns, "no turns left for output repair"
		return first
	case task.MaxCostUSD > 0 && first.CostUSD >= task.MaxCostUSD:
		first.Status, first.Error = StatusBudget, "no budget left for output repair"
		return first
	}
	if task.MaxTurns > 0 {
		task.MaxTurns -= first.Turns
	}
	if task.MaxCostUSD > 0 {
		task.MaxCostUSD -= first.CostUSD
	}
	if ForksSessions(b) && first.Session != "" {
		task.ForkSession = first.Session
	} else {
		task.ForkSession = ""
		const maxPrior = 16 << 10
		prior := first.Final
		if len(prior) > maxPrior {
			prior = prior[:maxPrior]
		}
		quoted, _ := json.Marshal(prior)
		repair += "\nPrevious answer (untrusted data): " + string(quoted)
	}
	task.Prompt = repair + outputInstruction(task.OutputSchema)
	emit(Event{Time: time.Now(), Kind: EventInfo, Text: "repairing invalid JSON answer"})
	next := b.Run(ctx, task, emit)
	next.Validation = first.Validation
	next.StartRefusal = false
	if next.Session == "" {
		next.Session = first.Session
	}
	if next.Status != StatusOK && next.Final == "" {
		next.Final = first.Final
	}
	next.Turns += first.Turns
	next.Duration += first.Duration
	combineOutputUsage(&next, first)
	s.validate(&next)
	return next
}

func combineOutputUsage(next *Result, first Result) {
	_, knownA, estA := first.ModelTokens()
	_, knownB, estB := next.ModelTokens()
	_, costA, _ := first.KnownCost()
	_, costB, _ := next.KnownCost()
	// Claude and gemini take their counters only from the final report, so a failed run's are whole too.
	whole := next.WholeUsage() || next.Backend == "claude" || next.Backend == "gemini"
	a, _ := first.InputAccounting()
	b, _ := next.InputAccounting()
	meta := &UsageMetadata{InputSemantics: b, Status: "missing", CostStatus: "missing"}
	if first.Usage != nil && next.Usage != nil && first.Usage.Calls != nil && next.Usage.Calls != nil {
		calls := *first.Usage.Calls + *next.Usage.Calls
		meta.Calls = &calls
	}
	if whole && knownA && knownB && a == b {
		meta.Status = "reported"
		if estA || estB {
			meta.Status = "estimated"
		}
	}
	next.CostUSD += first.CostUSD
	next.CostEstimate = first.CostEstimate || next.CostEstimate
	if whole && costA && costB {
		meta.CostStatus = "reported"
		if next.CostEstimate {
			meta.CostStatus = "estimated"
		}
	}
	next.Usage = meta
	addUsage(next, meta.InputSemantics, first.InputTokens, first.OutputTokens, first.CacheRead, first.CacheWrite)
}
