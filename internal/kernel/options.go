package kernel

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/cristiangirlea/harness/internal/egress"
)

// Options shares CLI, batch, and MCP configuration.
type Options struct {
	ParseCheck        bool   `json:"parse_check,omitempty" flag:"parse-check" desc:"Refuse edit_file and write_file changes that leave a Go or JSON file unparseable (api backend; default off)."`
	ShapeTools        bool   `json:"shape_tools,omitempty" flag:"shape-tools" desc:"Summarise large terminal, log and test results and keep the original behind a handle (api, and claude and codex with --gate; default off)."`
	Retrieval         string `json:"retrieval,omitempty" desc:"Project retrieval: off | optional | required (default off)."`
	RetrievalTenant   string `json:"retrieval_tenant,omitempty" flag:"retrieval-tenant" desc:"Authorized retrieval tenant ID; no credentials."`
	RetrievalProject  string `json:"retrieval_project,omitempty" flag:"retrieval-project" desc:"Authorized retrieval project ID."`
	RetrievalRevision string `json:"retrieval_revision,omitempty" flag:"retrieval-revision" desc:"Exact repository revision for approved knowledge."`
	RetrievalVersion  string `json:"retrieval_version,omitempty" flag:"retrieval-version" desc:"Pin an approved knowledge version; empty resolves active once."`

	Model    string `json:"model,omitempty" desc:"Model id for the backend (api default: claude-opus-5)."`
	Mode     Mode   `json:"mode,omitempty" desc:"Permission mode: readonly | ask | auto | yolo."`
	MaxTurns int    `json:"max_turns,omitempty" flag:"max-turns" desc:"Stop after this many model turns (api default 50)."`
	Effort   string `json:"effort,omitempty" desc:"Reasoning effort for api, codex and claude: low | medium | high | xhigh | max; empty uses the backend default."`

	// MCP contains resolved stdio-server config paths.
	MCP []string `json:"mcp,omitempty" desc:"MCP config files, in Claude Code's .mcp.json format."`

	// NoInstructions omits project instructions from the API prompt.
	NoInstructions bool `json:"no_instructions,omitempty" desc:"Skip the project instruction files HRN.md, AGENTS.md and CLAUDE.md (api backend)."`

	// NoContextEdits disables server-side clearing.
	NoContextEdits  bool `json:"no_context_edits,omitempty" desc:"Keep every tool result in the request instead of letting the server clear old ones (api backend)."`
	MaskToolResults int  `json:"mask_tool_results,omitempty" flag:"mask-tool-results" desc:"Keep the newest N tool results whole and replace older ones in the request with a one-line note, instead of server-side clearing (api backend; default 0, off)."`

	// Lean limits MCP servers and Claude skills; nil enables it.
	Lean *bool `json:"lean,omitempty" desc:"Load only this run's --mcp servers, and on claude no skills (default on; claude and codex backends). false loads every MCP server, plugin and skill your CLI is set up with."`

	// Skills preserves Claude skills in lean runs.
	Skills *bool `json:"skills,omitempty" desc:"Keep the claude CLI's skills and slash commands in a lean run (default off; claude backend)."`

	// AppendSystemPrompt follows the backend's system prompt.
	AppendSystemPrompt string `json:"append_system_prompt,omitempty" desc:"Text added after the backend's own system prompt, such as a rule or tool guidance (api and claude backends; at most 16 KiB)."`

	// NoSkills disables Claude skills.
	NoSkills bool `json:"no_skills,omitempty" desc:"Start the claude CLI with skills turned off (--disable-slash-commands) (claude backend)."`

	// CompactWindow bounds outgoing context without changing stored history.
	CompactWindow CompactWindow `json:"compact_window,omitempty" desc:"Compact at this many context tokens: 20480 to 1000000, or auto; api cannot enforce auto; claude requires at least 100000."`

	// AllowDangerous lifts command and environment guards.
	AllowDangerous bool `json:"allow_dangerous,omitempty" desc:"Lift the guard: let agents push, merge and deploy with your credentials, and let run_command run sudo, rm -rf / and the like."`

	// Gate is not named gate in JSON: a batch spec's gate is its list of check commands.
	Gate bool `json:"command_gate,omitempty" flag:"gate" desc:"Run the agent's commands, and a batch's gate commands, through the adanext-exec binary in PATH (its policy, tree kill and audit, and on api its timeout); the run does not start when it is missing or does not speak adanext-exec/1 (the api backend, and claude or codex in yolo mode only, claude with skills off; default off)."`

	// InheritEnv starts an agent CLI with the operator's whole environment
	// instead of the allowlisted one (sanitizedEnv); the guard still applies.
	InheritEnv bool `json:"inherit_env,omitempty" flag:"inherit-env" desc:"Start agent CLIs with your whole environment instead of an allowlisted one; the guard still applies (CLI backends)."`

	// Egress starts an allowlisting proxy for an agent CLI; the backend's own hosts are added to these.
	Egress HostList `json:"egress,omitempty" desc:"Point agent CLIs at a proxy of the run's own that tunnels HTTPS only to these exact host names, plus the backend's own; advisory: a process that ignores proxy variables is not stopped (CLI backends; default off)."`

	// Timeout ends the run when it passes; zero means no deadline.
	Timeout Duration `json:"timeout,omitempty" desc:"Stop the run after this long, e.g. 20m."`

	// MaxCostUSD caps estimated API cost.
	MaxCostUSD float64 `json:"max_cost_usd,omitempty" flag:"max-cost" desc:"Stop the api loop before a turn that would pass this estimated cost, in USD."`

	// TaskBudget gives the model a task-wide token ceiling.
	TaskBudget int `json:"task_budget,omitempty" desc:"Token ceiling the api backend gives the model to pace itself (min 20000)."`

	// NoSwitch prevents continuation on a partner backend.
	NoSwitch bool `json:"no_switch,omitempty" desc:"Stay on this backend when it reaches its usage limit, instead of carrying on on an enabled partner (claude and codex pair by default)."`

	// WaitLimit bounds a wait for a remembered usage-limit reset; zero never waits.
	WaitLimit Duration `json:"wait_limit,omitempty" flag:"wait-limit" desc:"When every eligible backend is at its usage limit, wait up to this long (e.g. 2h) for the soonest remembered reset, then start on that backend (default 0: end limited at once)."`

	// Issue is leased for the run so that a second run for it is refused.
	Issue    string `json:"issue,omitempty" desc:"GitHub issue this run works on (owner/name#N, its URL, or #N for this repository's origin); taken as a lease so a second run for it is refused."`
	TakeOver bool   `json:"take_over,omitempty" flag:"take-over" desc:"Take the issue lease from its current holder."`
}

// IsLean reports whether lean is on: unset or true.
func (o Options) IsLean() bool { return o.Lean == nil || *o.Lean }

// ValidateShape rejects unsupported options; empty mode permits caller defaults.
func (o Options) ValidateShape() error {
	if o.MaskToolResults < 0 {
		return fmt.Errorf("mask_tool_results %d is negative", o.MaskToolResults)
	}
	if o.Retrieval != "" && o.Retrieval != "off" && o.Retrieval != "optional" && o.Retrieval != "required" {
		return fmt.Errorf("invalid retrieval mode")
	}
	if o.Retrieval != "" && o.Retrieval != "off" && (o.RetrievalTenant == "" || o.RetrievalProject == "" || o.RetrievalRevision == "" || o.Model == "") {
		return fmt.Errorf("retrieval requires explicit tenant, project, revision and model")
	}
	if o.Mode != "" {
		if _, err := ParseMode(string(o.Mode)); err != nil {
			return err
		}
	}
	if o.Effort != "" && !slices.Contains(EffortLevels, o.Effort) {
		return fmt.Errorf("unknown effort %q (want %s)", o.Effort, strings.Join(EffortLevels, ", "))
	}
	// Windows escapes each quote and backslash on the command line, so they count twice.
	if n := len(o.AppendSystemPrompt) + strings.Count(o.AppendSystemPrompt, `"`) + strings.Count(o.AppendSystemPrompt, `\`); n > MaxAppendSystemPrompt {
		return fmt.Errorf("append_system_prompt takes %d bytes on a command line; at most %d fit", n, MaxAppendSystemPrompt)
	}
	if strings.ContainsRune(o.AppendSystemPrompt, 0) {
		return fmt.Errorf("append_system_prompt holds a NUL byte, which no command line can carry")
	}
	if err := o.CompactWindow.Check(); err != nil {
		return err
	}
	// An empty list in a batch task would quietly drop the spec's proxy.
	if o.Egress != nil && len(o.Egress) == 0 {
		return fmt.Errorf("egress is an empty list; leave it out to run without the proxy")
	}
	if err := egress.ValidateHosts(o.Egress); err != nil {
		return err
	}
	if math.IsNaN(o.MaxCostUSD) || math.IsInf(o.MaxCostUSD, 0) {
		return fmt.Errorf("max cost must be finite")
	}
	if o.WaitLimit < 0 || time.Duration(o.WaitLimit) > MaxLimitWindow {
		return fmt.Errorf("wait_limit %s: must be between 0 and %s", o.WaitLimit, time.Duration(MaxLimitWindow))
	}
	return ValidateLimits(time.Duration(o.Timeout), o.MaxCostUSD, o.TaskBudget)
}

// MaxAppendSystemPrompt reserves Windows command-line space.
const MaxAppendSystemPrompt = 16 << 10

// Over inherits unset values; non-nil pointers and lists override base.
func (o Options) Over(base Options) Options {
	ov, bv := reflect.ValueOf(&o).Elem(), reflect.ValueOf(base)
	for i := 0; i < ov.NumField(); i++ {
		if f := ov.Field(i); f.IsZero() {
			f.Set(bv.Field(i))
		}
	}
	return o
}

// Schema derives MCP properties from CLI option fields.
func (Options) Schema() map[string]any {
	props := map[string]any{}
	t := reflect.TypeOf(Options{})
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		p := map[string]any{"description": f.Tag.Get("desc")}
		switch f.Type {
		case reflect.TypeOf(Mode("")):
			p["type"] = "string"
			names := make([]any, 0, len(Modes))
			for _, m := range Modes {
				names = append(names, string(m))
			}
			p["enum"] = names
		case reflect.TypeOf(Duration(0)):
			p["type"] = "string"
		case reflect.TypeOf(CompactWindow("")):
			p["type"] = "string" // a decimal token count, or "auto"
		default:
			switch f.Type.Kind() {
			case reflect.String:
				p["type"] = "string"
			case reflect.Int:
				p["type"] = "integer"
			case reflect.Float64:
				p["type"] = "number"
			case reflect.Bool:
				p["type"] = "boolean"
			case reflect.Pointer:
				if f.Type.Elem().Kind() != reflect.Bool {
					panic(fmt.Sprintf("agent.Options.%s: no schema for %s", f.Name, f.Type))
				}
				p["type"] = "boolean"
			case reflect.Slice:
				p["type"] = "array"
				p["items"] = map[string]any{"type": "string"}
			default:
				panic(fmt.Sprintf("agent.Options.%s: no schema for %s", f.Name, f.Type))
			}
		}
		props[JSONName(f)] = p
	}
	return props
}

// JSONName returns the JSON field name.
func JSONName(f reflect.StructField) string {
	return strings.Split(f.Tag.Get("json"), ",")[0]
}

// MinTaskBudget is the smallest task budget the API accepts.
const MinTaskBudget = 20000

// ValidateLimits rejects unsupported execution limits.
func ValidateLimits(timeout time.Duration, maxCostUSD float64, taskBudget int) error {
	if timeout < 0 {
		return fmt.Errorf("timeout %s is negative", timeout)
	}
	if maxCostUSD < 0 {
		return fmt.Errorf("max cost %.2f is negative", maxCostUSD)
	}
	if taskBudget != 0 && taskBudget < MinTaskBudget {
		return fmt.Errorf("task budget %d is below the API minimum of %d tokens", taskBudget, MinTaskBudget)
	}
	return nil
}
