package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cristiangirlea/harness/internal/tools"
)

const DefaultAPIModel = "claude-opus-5"

const DefaultMaxTokens = 64000

// IsLoopbackHTTPURL limits local inference extensions to explicit loopback endpoints.
func IsLoopbackHTTPURL(base string) bool {
	u, err := url.Parse(base)
	return err == nil && u.Scheme == "http" && u.User == nil && u.RawQuery == "" && u.Fragment == "" &&
		(u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1")
}

// APIBackend runs the Anthropic Messages loop with local tools.
type APIBackend struct {
	Tools []tools.Tool
	// BaseURL and APIKey override ANTHROPIC_BASE_URL and the env credentials.
	BaseURL    string
	APIKey     string
	HTTPClient *http.Client
	MaxRetries int

	CostCeilingUSD float64
}

func NewAPIBackend() *APIBackend {
	return &APIBackend{Tools: tools.All(), MaxRetries: 3}
}

func (b *APIBackend) Name() string { return "api" }

// AppliesSystemPrompt reports support for appended guidance.
func (b *APIBackend) AppliesSystemPrompt() bool { return true }

func (b *APIBackend) offeredTools(task Task, mcpTools []tools.Tool) (map[string]tools.Tool, []apiTool) {
	if task.NoTools {
		return nil, nil
	}
	toolset := b.Tools
	if task.ShapeTools {
		toolset = append(append([]tools.Tool(nil), toolset...), tools.ReadOriginal())
	}
	toolset = append(append([]tools.Tool(nil), toolset...), mcpTools...)
	byName := map[string]tools.Tool{}
	var apiTools []apiTool
	for _, t := range toolset {
		if task.ParseCheck && (t.Name == "edit_file" || t.Name == "write_file") {
			t.Description += " With parse_check on, a change that leaves a .go or .json file unparseable is refused; make each edit whole."
		}
		if task.Mode == ModeReadOnly && t.Effect != tools.EffectRead {
			continue // don't offer tools the mode can never allow
		}
		byName[t.Name] = t
		schema := t.Schema
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": t.Properties}
			if len(t.Required) > 0 {
				schema["required"] = t.Required
			}
		}
		apiTools = append(apiTools, apiTool{Name: t.Name, Description: t.Description, InputSchema: schema})
	}
	return byName, apiTools
}

// ToolDefinitions excludes MCP tools until servers start.
func (b *APIBackend) ToolDefinitions(task Task) ([]byte, error) {
	_, apiTools := b.offeredTools(task, nil)
	return json.Marshal(apiTools)
}

func (b *APIBackend) Detect() (string, error) {
	if b.APIKey != "" {
		return "configured key", nil
	}
	if _, _, source := credentials(); source != "" {
		return source, nil
	}
	return "", errors.New("set ANTHROPIC_API_KEY (or ANTHROPIC_AUTH_TOKEN)")
}

func (b *APIBackend) client() (*apiClient, error) {
	c := &apiClient{baseURL: b.BaseURL, http: b.HTTPClient, maxRetries: b.MaxRetries}
	if c.baseURL == "" {
		c.baseURL = os.Getenv("ANTHROPIC_BASE_URL")
	}
	if c.baseURL == "" {
		c.baseURL = "https://api.anthropic.com"
	}
	if c.http == nil {
		// No overall timeout: responses stream for as long as the model works.
		c.http = &http.Client{}
	}
	c.apiKey = b.APIKey
	if c.apiKey == "" {
		c.apiKey, c.authToken, _ = credentials()
	}
	if c.apiKey == "" && c.authToken == "" {
		return nil, errors.New("no API credentials: set ANTHROPIC_API_KEY (or ANTHROPIC_AUTH_TOKEN)")
	}
	return c, nil
}

const systemPrompt = `You are an autonomous software engineering agent running inside a custom harness.

You work in a single workspace directory and act only through the provided tools. Paths are relative to the workspace root.

How to work:
- Investigate before changing: read the relevant files and search for existing patterns, then make focused changes that match the surrounding code.
- Prefer edit_file for changes to existing files; use write_file for new files.
- After changing code, verify it (build, tests, or running it) with run_command when that is possible.
- A tool call may be denied by the user's permission settings. Do not retry a denied call unchanged; adapt or explain what you need.
- When the task is done, reply with a short summary of what changed and how you verified it. If you could not finish, say what is blocking.`

func (b *APIBackend) Run(ctx context.Context, task Task, emit func(Event)) Result {
	return b.run(ctx, task, emit, nil)
}

func (b *APIBackend) run(ctx context.Context, task Task, emit func(Event), shape *outputShape) Result {
	started := time.Now()
	ctx, cancel := withTimeout(ctx, task)
	defer cancel()
	maxCostUSD := task.MaxCostUSD
	if b.CostCeilingUSD > 0 && !(maxCostUSD > 0 && maxCostUSD <= b.CostCeilingUSD) {
		maxCostUSD = b.CostCeilingUSD
	}
	model := task.Model
	if model == "" {
		model = DefaultAPIModel
	}
	res := Result{Backend: b.Name(), Model: model, CostEstimate: true}
	var req apiRequest
	saveConversation := func() {
		if task.RunDir == "" || task.Durable != nil {
			return
		}
		msgs := resumable(req.Messages)
		if len(msgs) == 0 {
			return
		}
		conv := Conversation{Model: res.Model, Messages: msgs, Retrieval: task.RetrievalState}
		if data, err := json.Marshal(conv); err == nil {
			_ = os.WriteFile(filepath.Join(task.RunDir, "messages.json"), data, 0o600)
		}
	}
	fail := func(status Status, err error) Result {
		res.Status = status
		res.Error = err.Error()
		emit(Event{Time: time.Now(), Kind: EventError, Text: err.Error()})
		saveConversation()
		return finish(&res, started)
	}
	refuse := func(err error) Result {
		res.StartRefusal = true
		return fail(StatusError, err)
	}
	if _, priced := priceOf(model); !priced {
		if b.CostCeilingUSD > 0 {
			return refuse(fmt.Errorf("cost ceiling cannot be enforced: no price known for %s", model))
		}
		text := fmt.Sprintf("no price known for %s: its cost is not estimated", model)
		if maxCostUSD > 0 {
			text = fmt.Sprintf("max_cost cannot be enforced: no price known for %s", model)
		}
		emit(Event{Time: time.Now(), Kind: EventInfo, Text: text})
	}
	if task.CompactWindow == "auto" {
		emit(Event{Time: time.Now(), Kind: EventInfo, Text: "compact_window: not enforced by the api backend"})
	}
	if task.NoSkills {
		emit(Event{Time: time.Now(), Kind: EventInfo, Text: "no_skills: not enforced by the api backend"})
	}
	if len(task.Egress) > 0 {
		emit(Event{Time: time.Now(), Kind: EventInfo, Text: "egress: not applied by the api backend; run_command children are not proxied"})
	}
	if err := CheckCompactWindow(b.Name(), task.CompactWindow); err != nil {
		return fail(StatusError, err)
	}
	compactWindow, _ := strconv.ParseInt(string(task.CompactWindow), 10, 64)
	var compaction apiCompaction

	if task.Durable != nil && len(task.MCP) != 0 {
		return refuse(errors.New("durable MCP execution requires an isolated executor; local MCP subprocesses are unsupported"))
	}
	if task.Durable != nil && task.AllowDangerous {
		return refuse(errors.New("allow_dangerous is not supported for durable jobs"))
	}
	client, err := b.client()
	if err != nil {
		return fail(StatusError, err)
	}
	ws, err := tools.NewWorkspace(task.Dir)
	if err != nil {
		return fail(StatusError, err)
	}
	ws.ChildEnv = task.ChildEnv
	ws.AllowDangerous = task.AllowDangerous
	ws.ShapeTools, ws.RunDir = task.ShapeTools, task.RunDir
	ws.ParseCheck = task.ParseCheck
	ws.OriginalInfo = func(text string) { emit(Event{Time: time.Now(), Kind: EventInfo, Text: text}) }
	if task.Gate {
		policy, done, err := tools.WriteGatePolicy(task.AllowDangerous)
		if err != nil {
			return fail(StatusError, err)
		}
		defer done()
		gate, err := tools.FindGate(ctx, append(os.Environ(), task.ChildEnv...), policy)
		if err != nil {
			return fail(StatusError, err)
		}
		ws.Gate, ws.GatePolicy, ws.RunContext = gate, policy, ctx
		emit(Event{Time: time.Now(), Kind: EventInfo, Text: "gate: run_command runs through " + gate})
	}
	maxTurns := task.MaxTurns
	if maxTurns <= 0 {
		maxTurns = 50
	}

	var mcpTools []tools.Tool
	if len(task.MCP) > 0 {
		clients, extra := startMCP(ctx, task, ws.Root, emit)
		defer func() {
			for _, c := range clients {
				_ = c.Close()
			}
		}()
		mcpTools = extra
	}
	byName, apiTools := b.offeredTools(task, mcpTools)

	shell, _ := tools.Shell()
	guard := "on (a few destructive or publishing command lines are refused)"
	if task.AllowDangerous {
		guard = "off (the operator passed --allow-dangerous)"
	}
	env := fmt.Sprintf("Workspace root: %s\nOS: %s\nShell for run_command: %s\nPermission mode: %s\nCommand guard: %s",
		ws.Root, runtime.GOOS, shell, task.Mode, guard)
	if ws.Gate != "" {
		env += "\nCommand gate: on (run_command runs through adanext-exec, whose policy may refuse a command)"
	}
	ephemeral := block{"type": "ephemeral"}

	system := []block{{"type": "text", "text": systemPrompt}}
	if !task.NoInstructions {
		if text, names, truncated, err := loadInstructions(ws); err != nil {
			emit(Event{Time: time.Now(), Kind: EventError, Text: "project instructions: " + err.Error()})
		} else if text != "" {
			system = append(system, block{"type": "text", "text": text})
			note := ""
			if truncated {
				note = ", truncated"
			}
			emit(Event{Time: time.Now(), Kind: EventInfo,
				Text: fmt.Sprintf("instructions: %s (%.1f KB%s)", strings.Join(names, ", "), float64(len(text))/1024, note)})
		}
	}
	if task.AppendSystemPrompt != "" {
		system = append(system, block{"type": "text", "text": task.AppendSystemPrompt})
	}
	// Cache tools, prompt, and instructions as one constant prefix.
	system = append(system, block{"type": "text", "text": env, "cache_control": ephemeral})

	req = apiRequest{
		Model:     model,
		MaxTokens: DefaultMaxTokens,
		System:    system,
		Tools:     apiTools,
		Thinking:  block{"type": "adaptive", "display": "summarized"},
		// Cache history as well as the constant prefix.
		CacheControl: ephemeral,
		Messages:     resumeMessages(task),
	}
	if task.NoThinking {
		req.Thinking = nil
		if IsLoopbackHTTPURL(client.baseURL) {
			req.ChatTemplateKwargs = block{"enable_thinking": false}
		}
	}
	if task.MaxTokens > 0 {
		req.MaxTokens = task.MaxTokens
	}
	if task.Effort != "" {
		req.OutputConfig = block{"effort": task.Effort}
	}
	if task.TaskBudget > 0 {
		if req.OutputConfig == nil {
			req.OutputConfig = block{}
		}
		// Leave remaining unset: the server counts down better across full-history resends.
		req.OutputConfig["task_budget"] = block{"type": "tokens", "total": task.TaskBudget}
		req.betas = append(req.betas, betaTaskBudget)
	}
	if task.MaskToolResults > 0 {
		emit(Event{Time: time.Now(), Kind: EventInfo, Text: fmt.Sprintf("mask_tool_results: the newest %d tool results stay whole; older ones are masked in the request", task.MaskToolResults)})
	}
	if !task.NoContextEdits && task.MaskToolResults <= 0 {
		// Server clearing cuts billed context without rewriting client history.
		req.ContextManagement = block{"edits": []block{{"type": "clear_tool_uses_20250919"}}}
		req.betas = append(req.betas, betaContextEdits)
	}
	if supportsDefaultFallbacks(model) {
		req.Fallbacks = "default"
		req.betas = append(req.betas, betaFallback)
	}

	onDelta := func(kind, text string) {
		k := EventText
		if kind == "thinking" {
			k = EventThinking
		}
		emit(Event{Kind: k, Text: text, Partial: true})
	}
	onBlock := func(bl block) {
		now := time.Now()
		switch bl["type"] {
		case "text":
			emit(Event{Time: now, Kind: EventText, Text: str(bl["text"]), Streamed: true})
		case "thinking":
			if t := str(bl["thinking"]); t != "" {
				emit(Event{Time: now, Kind: EventThinking, Text: t, Streamed: true})
			}
		}
	}

	durable, err := prepareDurable(task, &req, &res)
	if err != nil {
		res.RecoveryRequired = errors.Is(err, ErrRecoveryRequired)
		return fail(StatusError, err)
	}
	firstTurn := 1
	if durable != nil {
		// Unknown request effects forbid automatic retries.
		client.maxRetries = 0
		firstTurn = durable.checkpoint.NextTurn
		compaction = apiCompaction{k: durable.checkpoint.CompactionK, summary: durable.checkpoint.CompactionSummary,
			failedContext: durable.checkpoint.CompactionFailedContext}
		if durable.checkpoint.Finished {
			return durable.checkpoint.Result
		}
		if !durable.checkpoint.Deadline.IsZero() {
			var deadlineCancel context.CancelFunc
			ctx, deadlineCancel = context.WithDeadline(ctx, durable.checkpoint.Deadline)
			defer deadlineCancel()
		}
	}
	durableFailure := func(err error) Result {
		if durable.checkpoint.Pending == nil && ctx.Err() != nil && err == ctx.Err() {
			return fail(stopStatus(ctx), ctx.Err())
		}
		res.RecoveryRequired = true
		return fail(StatusError, fmt.Errorf("durable execution: %w", err))
	}
	resultPtr := func(result Result) *Result { return &result }
	requestPhase := func(turn int) (*apiResponse, bool, *Result) {
		if durable != nil && len(durable.checkpoint.Response) != 0 {
			msg, err := durable.response()
			if err != nil {
				return nil, false, resultPtr(durableFailure(err))
			}
			return msg, true, nil
		}
		if durable != nil {
			if err := ctx.Err(); err != nil {
				return nil, false, resultPtr(fail(stopStatus(ctx), err))
			}
			durable.checkpoint.Pending = &PendingOperation{Kind: "model", ID: fmt.Sprintf("turn-%d", turn)}
			if err := durable.persist(ctx, "model_intent", req, res); err != nil {
				return nil, false, resultPtr(durableFailure(err))
			}
		}
		return nil, false, nil
	}
	outgoing := func(req apiRequest) apiRequest {
		req.Messages = compaction.messages(task.Prompt, req.Messages)
		if task.MaskToolResults > 0 {
			req.Messages = maskToolResults(req.Messages, task.MaskToolResults, func(name string, input json.RawMessage) string {
				if t, ok := byName[name]; ok && t.Summary != nil {
					return t.Summary(input)
				}
				return name
			})
		}
		return req
	}
	compact := func(turn int) *Result {
		if compactWindow == 0 || turn >= maxTurns || res.ContextTokens < compactWindow || ctx.Err() != nil ||
			compaction.failedContext > 0 && res.ContextTokens-compaction.failedContext < compactionMaxTokens ||
			maxCostUSD > 0 && res.CostUSD >= maxCostUSD || durable != nil && durable.checkpoint.Pending != nil {
			return nil
		}
		summaryReq := outgoing(req)
		summaryReq.Messages = append([]apiMessage(nil), summaryReq.Messages...)
		last := len(summaryReq.Messages) - 1
		summaryReq.Messages[last].Content = append(append([]block(nil), summaryReq.Messages[last].Content...), block{"type": "text", "text": compactionPrompt})
		summaryReq.MaxTokens = compactionMaxTokens
		summaryReq.ToolChoice = block{"type": "none"}
		// Reserve the summary's output budget for continuation text.
		summaryReq.Thinking, summaryReq.OutputConfig, summaryReq.CacheControl = nil, nil, nil
		if IsLoopbackHTTPURL(client.baseURL) {
			summaryReq.ChatTemplateKwargs = block{"enable_thinking": false}
		}
		if durable != nil {
			durable.checkpoint.Pending = &PendingOperation{Kind: "model", ID: fmt.Sprintf("compaction-turn-%d", turn)}
			if err := durable.persist(ctx, "compaction_intent", req, res); err != nil {
				return resultPtr(durableFailure(err))
			}
		}
		msg, err := client.stream(ctx, summaryReq, func(string, string) {}, func(block) {})
		var usage *Usage
		if msg != nil {
			usage = accountAPIUsage(&res, msg, model)
			emit(Event{Time: time.Now(), Kind: EventUsage, Usage: usage})
		}
		var summary string
		if err == nil {
			summary, err = compactionSummary(msg)
		}
		if err == nil {
			compaction = apiCompaction{k: len(req.Messages), summary: summary}
		} else {
			compaction.failedContext = res.ContextTokens
		}
		if durable != nil {
			durable.checkpoint.CompactionK = compaction.k
			durable.checkpoint.CompactionSummary = compaction.summary
			durable.checkpoint.CompactionFailedContext = compaction.failedContext
			durable.checkpoint.Pending = nil
			if saveErr := durable.persist(ctx, "compaction_complete", req, res); saveErr != nil {
				return resultPtr(durableFailure(saveErr))
			}
		}
		if err != nil {
			emit(Event{Time: time.Now(), Kind: EventError, Text: "compaction: " + err.Error()})
			return nil
		}
		emit(Event{Time: time.Now(), Kind: EventCompaction, Text: "compact_window", Usage: &Usage{ContextTokens: res.ContextTokens}})
		emit(Event{Time: time.Now(), Kind: EventInfo, Text: "compaction summary: " + summary})
		return nil
	}
	streamPhase := func(turn int, msg *apiResponse, restoredResponse bool) ([]block, string, *apiResponse, *Result) {
		var err error
		if !restoredResponse {
			for {
				msg, err = client.stream(ctx, outgoing(req), onDelta, onBlock)
				retry := err != nil && dropContextEdits(&req, err)
				if err != nil && durable != nil {
					var apiErr *apiError
					if errors.As(err, &apiErr) && apiErr.Status >= 400 && apiErr.Status < 500 && !apiErr.retryable() {
						// A definite rejection had no effect; Finished stops a resume resending it.
						durable.checkpoint.Pending = nil
						rejected := res
						if !retry {
							durable.checkpoint.Finished = true
							rejected.Status, rejected.Error = StatusError, err.Error()
						}
						if saveErr := durable.persist(ctx, "model_rejected", req, rejected); saveErr != nil {
							return nil, "", nil, resultPtr(durableFailure(saveErr))
						}
					}
				}
				if !retry {
					break
				}
				emit(Event{Time: time.Now(), Kind: EventInfo, Text: "context management refused by the API; retrying without it"})
				if durable != nil {
					if err := ctx.Err(); err != nil {
						return nil, "", nil, resultPtr(fail(stopStatus(ctx), err))
					}
					durable.checkpoint.Pending = &PendingOperation{Kind: "model", ID: fmt.Sprintf("turn-%d", turn)}
					if err := durable.persist(ctx, "model_intent", req, res); err != nil {
						return nil, "", nil, resultPtr(durableFailure(err))
					}
				}
			}
		}

		if msg != nil && !restoredResponse {
			usage := accountAPIUsage(&res, msg, model)
			res.ContextTokens = usage.ContextTokens
			emit(Event{Time: time.Now(), Kind: EventUsage, Usage: usage})
		}
		if err != nil && durable != nil && durable.checkpoint.Pending != nil {
			return nil, "", nil, resultPtr(durableFailure(err))
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, "", nil, resultPtr(fail(stopStatus(ctx), ctx.Err()))
			}
			return nil, "", nil, resultPtr(fail(StatusError, err))
		}
		if msg.Model != "" {
			res.Model = msg.Model
			res.ModelReported = true
		}
		if present(msg.ContextManagement) {
			// Preserve edits for context-cost comparisons.
			var compact bytes.Buffer
			if json.Compact(&compact, msg.ContextManagement) != nil {
				compact.Reset()
				compact.Write(msg.ContextManagement)
			}
			emit(Event{Time: time.Now(), Kind: EventInfo, Text: "server context management, turn " + strconv.Itoa(turn) + ": " + compact.String()})
		}
		// Return assistant blocks verbatim to preserve thinking signatures.
		if !restoredResponse {
			req.Messages = append(req.Messages, apiMessage{Role: "assistant", Content: msg.Content})
			if durable != nil {
				data, err := json.Marshal(msg)
				if err != nil {
					return nil, "", nil, resultPtr(durableFailure(err))
				}
				durable.checkpoint.Response = data
				durable.checkpoint.InvalidInput = msg.invalidInput
				durable.checkpoint.Pending = nil
				if err := durable.persist(ctx, "model_response", req, res); err != nil {
					return nil, "", nil, resultPtr(durableFailure(err))
				}
			}
		}

		var calls []block
		var text strings.Builder
		for _, bl := range msg.Content {
			switch bl["type"] {
			case "text":
				text.WriteString(str(bl["text"]))
			case "tool_use":
				calls = append(calls, bl)
			}
		}

		return calls, text.String(), msg, nil
	}
	toolsPhase := func(msg *apiResponse, calls []block) *Result {
		var results []block
		if durable == nil {
			results = b.runTools(ctx, ws, task, calls, msg.invalidInput, byName, emit)
		} else {
			var err error
			results, err = durable.runTools(ctx, ws, task, calls, msg.invalidInput, byName, emit, req, &res)
			if err != nil {
				return resultPtr(durableFailure(err))
			}
		}
		req.Messages = append(req.Messages, apiMessage{Role: "user", Content: results})
		return nil
	}
	stopPhase := func(turn int, msg *apiResponse, text string) *Result {
		switch msg.StopReason {
		case "refusal":
			category, explanation := "", ""
			if msg.StopDetails != nil {
				category, explanation = msg.StopDetails.Category, msg.StopDetails.Explanation
			}
			return resultPtr(fail(StatusRefused, fmt.Errorf("model declined (%s): %s", category, explanation)))
		case "max_tokens":
			return resultPtr(fail(StatusError, errors.New("response hit max_tokens")))
		case "pause_turn":
			if durable != nil {
				durable.checkpoint.Response = nil
				durable.checkpoint.InvalidInput = nil
				durable.checkpoint.ToolResults = nil
				durable.checkpoint.NextTurn = turn + 1
				if err := durable.persist(ctx, "turn_complete", req, res); err != nil {
					return resultPtr(durableFailure(err))
				}
			}
			return nil
		case "tool_use":
		default:
			res.Status = StatusOK
			res.Final = text
			if shape == nil {
				res.Final = strings.TrimSpace(text)
			}
			if repair := shape.validate(&res); repair != "" {
				emit(Event{Time: time.Now(), Kind: EventInfo, Text: "repairing invalid JSON answer"})
				req.Messages = append(req.Messages, apiMessage{Role: "user", Content: []block{{"type": "text", "text": repair}}})
				req.Tools = nil
				return nil
			}
			if durable != nil {
				durable.checkpoint.Finished = true
				if err := durable.persist(ctx, "finished", req, res); err != nil {
					return resultPtr(durableFailure(err))
				}
				return resultPtr(durable.checkpoint.Result)
			}
			saveConversation()
			return resultPtr(finish(&res, started))
		}
		if durable != nil {
			durable.checkpoint.Response = nil
			durable.checkpoint.InvalidInput = nil
			durable.checkpoint.ToolResults = nil
			durable.checkpoint.NextTurn = turn + 1
			if err := durable.persist(ctx, "turn_complete", req, res); err != nil {
				return resultPtr(durableFailure(err))
			}
		}
		return nil
	}
	if durable != nil && durable.checkpoint.Boundary == "turn_complete" && len(req.Messages) > 0 && req.Messages[len(req.Messages)-1].Role == "user" {
		if result := compact(firstTurn - 1); result != nil {
			return *result
		}
	}
	for turn := firstTurn; ; turn++ {
		if turn > maxTurns {
			return fail(StatusMaxTurns, fmt.Errorf("stopped after %d turns", maxTurns))
		}
		if maxCostUSD > 0 && res.CostUSD >= maxCostUSD && (durable == nil || len(durable.checkpoint.Response) == 0) {
			return fail(StatusBudget, fmt.Errorf("cost estimate $%.4f reached the $%.4f limit after turn %d", res.CostUSD, maxCostUSD, res.Turns))
		}
		res.Turns = turn
		msg, restoredResponse, result := requestPhase(turn)
		if result != nil {
			return *result
		}
		calls, text, msg, result := streamPhase(turn, msg, restoredResponse)
		if result != nil {
			return *result
		}
		if msg.StopReason == "tool_use" {
			if res.Validation != nil {
				return fail(StatusError, errors.New("unexpected tool call during output repair"))
			}
			if result := toolsPhase(msg, calls); result != nil {
				return *result
			}
		}
		if result := stopPhase(turn, msg, text); result != nil {
			return *result
		}
		if msg.StopReason == "tool_use" {
			if result := compact(turn); result != nil {
				return *result
			}
		}
	}
}

func accountAPIUsage(res *Result, msg *apiResponse, model string) *Usage {
	turn := Result{InputTokens: msg.Usage.InputTokens, OutputTokens: msg.Usage.OutputTokens,
		CacheRead: msg.Usage.CacheReadInputTokens, CacheWrite: msg.Usage.CacheCreationInputTokens}
	if addUsage(res, "exclusive_cache", turn.InputTokens, turn.OutputTokens, turn.CacheRead, turn.CacheWrite) {
		// Fallback turns must use their serving model's price.
		res.CostUSD += estimateCost(servedModel(msg.Model, model), turn)
	} else {
		res.Usage.CostStatus = "missing"
	}
	return &Usage{Model: servedModel(msg.Model, model), InputTokens: turn.InputTokens, OutputTokens: turn.OutputTokens,
		CacheRead: turn.CacheRead, CacheWrite: turn.CacheWrite, ContextTokens: turn.InputTokens + turn.CacheRead + turn.CacheWrite}
}

func (b *APIBackend) runTools(ctx context.Context, ws *tools.Workspace, task Task, calls []block, invalid map[string]string, byName map[string]tools.Tool, emit func(Event)) []block {
	results := make([]block, len(calls))
	var emitMu sync.Mutex
	result := func(i int, name, out string, isError bool) {
		emitMu.Lock()
		emit(Event{Time: time.Now(), Kind: EventToolResult, Tool: name, CallID: str(calls[i]["id"]), Text: out, IsError: isError})
		emitMu.Unlock()
		r := block{"type": "tool_result", "tool_use_id": str(calls[i]["id"]), "content": out}
		if isError {
			r["is_error"] = true
		}
		results[i] = r
	}

	type job struct {
		i     int
		tool  tools.Tool
		input json.RawMessage
	}
	var reads, others []job

	// Decide approvals up front and in order, so prompts never interleave.
	for i, call := range calls {
		name, id := str(call["name"]), str(call["id"])
		input, _ := json.Marshal(call["input"])
		t, ok := byName[name]
		summary := name
		if ok && t.Summary != nil {
			summary = t.Summary(input)
		}
		emit(Event{Time: time.Now(), Kind: EventToolCall, Tool: name, CallID: id, Input: input, Text: summary})
		refusal := refusalOf(t, ws, input)
		switch {
		case !ok:
			result(i, name, fmt.Sprintf("unknown tool %q", name), true)
		case invalid[id] != "":
			result(i, name, "tool input was not valid JSON: "+invalid[id], true)
		// Refuse before asking: a yes for a call the guard refuses is wasted.
		case refusal != "":
			result(i, name, tools.GuardError(refusal).Error(), true)
		case !allowed(task, t, input):
			result(i, name, "Permission denied by the user's harness settings.", true)
		case t.Effect == tools.EffectRead:
			reads = append(reads, job{i, t, input})
		default:
			others = append(others, job{i, t, input})
		}
	}

	run := func(j job) {
		out, err := j.tool.Run(ctx, ws, j.input)
		if err != nil {
			if out == "" {
				out = err.Error()
			} else {
				out += "\n" + err.Error()
			}
		}
		result(j.i, j.tool.Name, out, err != nil)
	}

	// Only reads may overlap; keep side effects in model order.
	var wg sync.WaitGroup
	for _, j := range reads {
		wg.Add(1)
		go func() { defer wg.Done(); run(j) }()
	}
	wg.Wait()
	for _, j := range others {
		run(j)
	}
	return results
}

func refusalOf(t tools.Tool, ws *tools.Workspace, input json.RawMessage) string {
	if t.Refuse == nil {
		return ""
	}
	return t.Refuse(ws, input)
}

func allowed(task Task, t tools.Tool, input json.RawMessage) bool {
	switch {
	case t.Effect == tools.EffectRead:
		return true
	case task.Mode == ModeYolo:
		return true
	case task.Mode == ModeAuto && t.Effect == tools.EffectWrite:
		return true
	case task.Mode == ModeReadOnly:
		return false
	}
	if task.Approve == nil {
		return false
	}
	return task.Approve(ApprovalRequest{Tool: t.Name, Summary: t.ApprovalSummary(input)})
}

func resumeMessages(task Task) []apiMessage {
	var msgs []apiMessage
	if task.Resume != nil {
		msgs = append(msgs, task.Resume.Messages...)
	}
	return append(msgs, apiMessage{Role: "user", Content: []block{{"type": "text", "text": task.Prompt}}})
}

// The API refuses history ending with unanswered tool calls.
func resumable(msgs []apiMessage) []apiMessage {
	if n := len(msgs); n > 0 && msgs[n-1].Role == "assistant" {
		for _, bl := range msgs[n-1].Content {
			if bl["type"] == "tool_use" {
				return msgs[:n-1]
			}
		}
	}
	return msgs
}

// Retry without context management when the API refuses it.
func dropContextEdits(req *apiRequest, err error) bool {
	var apiErr *apiError
	if req.ContextManagement == nil || !errors.As(err, &apiErr) || apiErr.Status != 400 {
		return false
	}
	if !strings.Contains(apiErr.Message, "context_management") && !strings.Contains(apiErr.Message, betaContextEdits) {
		return false
	}
	req.ContextManagement = nil
	kept := req.betas[:0]
	for _, b := range req.betas {
		if b != betaContextEdits {
			kept = append(kept, b)
		}
	}
	req.betas = kept
	return true
}

func supportsDefaultFallbacks(model string) bool {
	return model == "claude-opus-5" || model == "claude-fable-5-1"
}

// price is USD per million tokens.
type price struct {
	in, out float64
	// cacheRead overrides 0.1x input; writes cost 1.25x.
	cacheRead float64
}

// First-party rates may differ from Bedrock and Vertex.
var prices = map[string]price{
	"claude-fable-5-1":  {in: 10, out: 50, cacheRead: 0.25},
	"claude-mythos-5-1": {in: 10, out: 50},
	"claude-fable-5":    {in: 10, out: 50},
	"claude-opus-5-5":   {in: 4, out: 20, cacheRead: 0.20},
	"claude-opus-5":     {in: 5, out: 25},
	"claude-opus-4-8":   {in: 5, out: 25},
	"claude-opus-4-7":   {in: 5, out: 25},
	"claude-opus-4-6":   {in: 5, out: 25},
	"claude-sonnet-5":   {in: 2, out: 10},
	"claude-sonnet-4-6": {in: 3, out: 15},
	"claude-haiku-4-5":  {in: 1, out: 5},
}

var datedSuffix = regexp.MustCompile(`[-@]\d{8}$`)

func priceOf(model string) (price, bool) {
	if p, ok := prices[model]; ok {
		return p, true
	}
	p, ok := prices[datedSuffix.ReplaceAllString(model, "")]
	return p, ok
}

func servedModel(reported, requested string) string {
	if _, ok := priceOf(reported); ok {
		return reported
	}
	return requested
}

func estimateCost(model string, r Result) float64 {
	p, ok := priceOf(model)
	if !ok {
		return 0
	}
	cacheRead := p.cacheRead
	if cacheRead == 0 {
		cacheRead = 0.1 * p.in
	}
	return (float64(r.InputTokens)*p.in + float64(r.CacheRead)*cacheRead +
		1.25*float64(r.CacheWrite)*p.in + float64(r.OutputTokens)*p.out) / 1e6
}
