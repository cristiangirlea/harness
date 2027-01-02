// Command hrn runs coding tasks through API or CLI backends with uniform records.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/cristiangirlea/harness/internal/remote"
	"github.com/cristiangirlea/harness/internal/resolve"
	"io"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/batch"
	"github.com/cristiangirlea/harness/internal/eval"
	"github.com/cristiangirlea/harness/internal/followup"
	"github.com/cristiangirlea/harness/internal/game"
	"github.com/cristiangirlea/harness/internal/hrnmcp"
	"github.com/cristiangirlea/harness/internal/limits"
	"github.com/cristiangirlea/harness/internal/mask"
	"github.com/cristiangirlea/harness/internal/mcp"
	"github.com/cristiangirlea/harness/internal/prefs"
	"github.com/cristiangirlea/harness/internal/purpose"
	"github.com/cristiangirlea/harness/internal/quota"
	"github.com/cristiangirlea/harness/internal/report"
	"github.com/cristiangirlea/harness/internal/runlog"
	"github.com/cristiangirlea/harness/internal/tools"
)

const usage = `hrn — personal agent harness

Usage:
  hrn run [flags] [--account NAME] <prompt...>     run a task (prompt from args, or stdin when omitted or "-")
  hrn feed -b BACKEND --task TEXT [flags]
                                 process JSONL items as parallel read-only runs
  hrn a2a                         answer one authenticated Agent2Agent fixture request on stdin
  hrn a2a serve RUN_ID            serve one run's status on IPv4 loopback
  hrn a2a ask [SSH_ALIAS]         send stdin for one text review, locally or over SSH
  hrn a2a review-peer             handle one review session on stdin and stdout
  hrn exec --protocol v1          run one recorded task over the supervisor JSONL protocol
  hrn backends                    show enabled backends, default, availability and limits
  hrn backends set --only NAMES [--default NAME] [--local-api URL] [--billing plan|metered] [--max-cost USD] [--provider NAME=TARGET] [--account BACKEND=NAME:PATH]... [--account-reserve N]
                                  replace the backend preference (comma-separated names)
  hrn backends reset              remove the backend preference
  hrn remote submit|show|events|cancel [flags]
                                 use the durable control API
  hrn knowledge import|search|inspect|active|activate|disable|rollback request.json
                                 manage approved project knowledge through the control API
  ` + proposeUsage + `
                                 draft project knowledge from successful runs
  hrn retrieval fixture|compare [flags]
  hrn retrieval pack --adamap ABSOLUTE_PATH --sha256 HEX
                                 compare saved evidence without model calls
  hrn version                     print the hrn version, Go version and commit, and a newer release if there is one
  hrn update [--main | --ref REF | --file PATH] [--restart-mcp [--mcp-wait DURATION]] [--dry-run] [--rollback]
                                 replace every hrn on this computer with the newest release (default), a
                                 go install of REF (--main is --ref main) or a binary already built, each
                                 under a backup beside it, and restart a running hrn watch; --restart-mcp also
                                 restarts a shared hrn mcp --http, waiting up to --mcp-wait (default 30m)
                                 for its running calls to end; --rollback puts the
                                 backups back
  hrn runs [-n N]                 list recent runs
  hrn runs prune --older-than AGE remove old runs and records (--keep N, --dry-run)
  hrn show [--json] <run-id>      replay a recorded run
  hrn flow <run-or-batch-id>      show a run or batch execution tree (--level simple|technical|debug, --json)
  hrn show -f <run-id>            follow a run as it happens, until it ends (--follow)
  hrn show --usage [--json] <id>  a run's model calls, one row each: tokens, context, compactions
  hrn watch [--addr HOST:PORT] [--lan[=NAME]] [--voice PROGRAM [--voice-arg ARG ...]] [--public https://HOST --access-team TEAM.cloudflareaccess.com --access-aud TAG [--owner-email ADDR ...]]
                                 a local page that follows runs and batches live (default 127.0.0.1:8089,
                                 loopback only); --lan also serves it, read-only and without a login,
                                 on this computer's private network addresses, for a phone, with a QR
                                 code; --lan=NAME only on one adapter (its name or address);
                                 --public serves a Cloudflare Tunnel on loopback, checking Access on every request;
                                 --voice speaks Ada's sentences through a speech program on this computer
                                 (its full path; --voice-arg, repeated, gives its arguments)
  hrn bot [--addr HOST:PORT] [--voice PROGRAM [--voice-arg ARG ...]]
                                 Ada, hrn watch's bot, in a small window: says what hrn is doing in plain UK
                                 English, out loud and as notifications, with skip, snooze and a few
                                 spoken commands; serves hrn watch on loopback unless one already does;
                                 --voice as for hrn watch
  hrn bot stats                   your level, this week's experience and your badges, from hrn's records
  hrn mcp [--dir PATH] [--allow-dangerous-runs] [--retrieval-profile FILE] [--http HOST:PORT --token-file FILE]
                                 serve hrn as an MCP server on stdio; --dir is the default workspace (default: current
                                 directory); allow_dangerous is refused unless --allow-dangerous-runs is given;
                                 --http serves Streamable HTTP at /mcp on a loopback address instead, to clients
                                 sending "Authorization: Bearer" with the token in --token-file
  hrn cooperate --trusted-local --check FILE <pair.json>
                                 run two offline format fixtures and check their combination
  hrn cooperate show <id>         read the private historical report
  hrn batch [flags] <tasks.json>  run tasks in parallel, each in its own git worktree, with gates and retries
  hrn batch show [--json] <id>    reprint a batch's table, while it runs or afterwards
  hrn batch diff <id> <task-id>   what one task changed, as a diff on stdout
  hrn batch verify --check FILE (--trusted-local | --policy FILE) <id> <task-id>...
                                  check selected commits together without merging
  hrn batch merge [--squash] [--rm] <id> [task-id...]
                                 merge passed tasks; --rm removes worktrees and branches merged in this call
  hrn batch rm <batch-id>         remove the worktrees and branches a batch created
  hrn eval [flags] <eval.json>    run a task set across a matrix of backends, models and efforts
  hrn eval show <eval-id>         reprint a saved eval
  hrn eval list [-n N]            list saved evals, newest first
  hrn eval diff [--json] <a> <b>  two evals side by side: did the change help
  hrn eval setup [--base REF] <eval.json>
                                 the same tasks with the base's setup files and this branch's: did the setup change help
  hrn route show                 show purpose routing rows
  hrn route set <purpose> [-b NAME] [-m MODEL] [--effort LEVEL]
                                 replace a routing row by hand
  hrn route from-eval <id> [--margin 0.05]
                                 print and save rows from measured eval results
  hrn report [flags]              tables over the finished runs and the batches: pass rate, duration, turns, cost
  hrn gc [--apply] [--grace D] [--idle D] [--min-idle D] [--free-below SIZE] [--slot-cap SIZE] [PATH...]
                                 list worktrees whose work is merged (pull request merged at their commit, or a
                                 finished batch's commit on origin's default branch) and build caches (CACHEDIR.TAG)
                                 idle past --idle or, on a drive below --free-below, past --min-idle; --apply
                                 removes or trims caches and removes the worktrees and their branches. PATH is a repository or a folder of
                                 them (default: the current one)
  hrn ws take [--repo DIR] [--branch NAME] [--base REF] [--for TEXT] [--max N] [--no-fetch]
                                 lease a reusable worktree of the repository (<main checkout>/.hrn/slots/<n>, up to
                                 --max, default 5, at most 10), on --branch or detached at origin's default branch, fetched, and
                                 print only its path: cd "$(hrn ws take --branch fix-x)"
  hrn ws free [PATH]              give the slot back once its work is pushed: HEAD detached, lease removed
  hrn ws list [--repo DIR] [--json]
                                 the slots: who holds each, since when, its branch and what is in it
  hrn ws issues [--json] [--free owner/name#N]
                                 the issue leases (hrn run --issue): who holds each, on which branch, or which
                                 pull request; --free removes one no running process holds
  hrn plugin list [--json]         list available plugins
  hrn plugin info <name> [--json]  show a plugin's version and capabilities
  hrn plugin install <name|owner/repo>[@tag] [--name NAME] [--json]
                                   verify and install a plugin release
  hrn plugin call <name> <capability> [--input JSON | --input-file FILE] [--timeout D] [--json]
                                 call a plugin capability and record the run
  hrn scripts hint                a Claude Code PreToolUse hook: names the kept script (a matches: header)
                                 that covers the inline script a command is about to run; advice only

Run flags:
  When backend, model and effort are all unset, use the purpose row in route.json before falling back to defaults.
  -b, --backend NAME   api | claude | codex | gemini | opencode | agy, an enabled one once hrn backends set
                       a preference (default: the preference, else api if credentials exist, else claude)
  -m, --model NAME     model id (api default: claude-opus-5)
  -C, --dir PATH       workspace directory (default: current directory)
      --mode MODE      readonly | ask | auto | yolo (default: ask)
      --max-turns N    stop after N model turns (default 50 for api)
      --effort LEVEL   low | medium | high | xhigh | max (api, codex and claude; unset uses backend default)
      --json           print events as JSON lines instead of formatted output
      --thinking       show model thinking summaries
      --mcp FILE       MCP config (Claude Code .mcp.json format); repeatable. ~/.hrn/mcp.json is loaded when present
      --no-instructions
                       skip the project instruction files (api backend)
      --no-context-edits
                       keep every tool result in the request instead of letting the server clear old ones (api backend)
      --mask-tool-results N
                       keep the newest N tool results whole and mask older ones in the request, instead of
                       server-side clearing (api backend; 0, the default, is off)
      --lean=false     load every MCP server, plugin and skill your CLI is set up with; by default
                       claude and codex start with only the run's --mcp servers, and claude without skills
      --skills         keep claude's skills and slash commands in a lean run (claude backend)
      --compact-window N
                       compact claude's conversation at N tokens of context, 100000 to 1000000, or auto
                       (claude backend; unset keeps Claude Code's own threshold)
      --append-system-prompt TEXT
                       add TEXT after the backend's own system prompt, such as a rule (api and claude; at most 16 KiB)
      --no-skills      start claude with skills turned off (claude backend)
      --continue ID    continue a finished run, on its backend or, with -b, on another one
      --fresh          with --continue: start a new session, handed the earlier run over from its record
                       (task, outcome, changed files, gate results) instead of resuming or forking its session
      --retrieval-refresh  with --continue: refresh a moved retrieval pin on a fresh hand-over
      --resume         with --continue: resume or fork the saved session rather than the codex fresh default
      --output-schema FILE
                       Validate the final JSON answer against the schema in FILE, with one repair.
      --purpose CATEGORY
                       review | debug | implement | refactor | test | research | plan | ops
      --timeout D      stop the run after D (e.g. 20m)
      --max-cost USD   stop the api loop before a turn that would pass this estimated cost
      --task-budget N  token ceiling the api backend gives the model to pace itself (min 20000)
      --shape-tools    summarises large terminal, log and test results and keeps the original behind a handle (api, and claude and codex with --gate; off by default)
      --parse-check    refuse edit_file and write_file changes that leave a .go or .json file unparseable (api backend; off by default)
      --gate           run commands through adanext-exec from PATH; the run does not start without it (api, and claude or codex in --mode yolo, claude without skills; off by default)
      --retrieval MODE  off | optional | required
      --retrieval-tenant ID
      --retrieval-project ID
      --retrieval-revision SHA
      --retrieval-version ID
      --allow-dangerous
                       lift the guard: agents may push, merge and deploy with your credentials
                       (every backend), and run_command may run sudo, rm -rf / and the like
      --inherit-env    start agent CLIs with your whole environment instead of an allowlisted one
      --egress HOSTS   point agent CLIs at a proxy of the run's own that tunnels HTTPS only to these
                       exact host names (comma list, repeatable) and the backend's own; advisory
      --no-switch      stay on this backend at its usage limit instead of using an enabled partner
      --wait-limit D   when every eligible backend is at its usage limit, wait up to D (e.g. 2h) for the
                       soonest remembered reset, then start on that backend (default 0: end limited)
      --issue REF      the GitHub issue this run works on (owner/name#N, its URL, or #N for origin's
                       repository), leased so a second run for it is refused, and claimed on GitHub
      --take-over      take the issue lease from its current holder

Eval flags:
      --parallel N     cells at once (default: the file's value, else 4)
      --keep           keep the worktrees and branches instead of removing them
      --json           print the eval record as JSON (progress goes to stderr)
  -v, --verbose        show each agent's tool calls

Batch flags:
      --parallel N     agents at once (default: the file's value, else 4)
      --allow-dirty    start even though the repository has uncommitted changes
      --squash         merge: one commit per task instead of a merge commit
      --json           print the batch record as JSON (progress goes to stderr)
  -v, --verbose        show each agent's tool calls

Report flags:
      --since WINDOW   only runs and batches started within the window, e.g. 7d, 36h, 90m (default: all)
      --by KEY         group runs by backend (default), model, dir, purpose, routed or day
      --json           print the tables as JSON

Remote commands use HRN_SERVER_URL, HRN_TENANT_TOKEN, and optional HRN_SERVER_CA_FILE.
Runs are recorded under ~/.hrn/runs (override with HRN_HOME).
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	code := 0
	switch os.Args[1] {
	case "run":
		code, err = cmdRun(os.Args[2:])
	case "feed":
		code, err = cmdFeed(os.Args[2:])
	case "a2a":
		if len(os.Args) == 3 && os.Args[2] == "review-peer" {
			err = reviewPeer(context.Background(), os.Getenv("HRN_A2A_TOKEN"), os.Stdin, os.Stdout, claudeTextReview)
		} else if len(os.Args) >= 3 && os.Args[2] == "ask" {
			err = askReview(os.Args[3:], os.Stdin, os.Stdout, os.Stderr, reviewCommand)
		} else if len(os.Args) == 4 && os.Args[2] == "serve" {
			err = serveA2AStatus(os.Getenv("HRN_A2A_TOKEN"), os.Args[3], os.Stdout)
		} else if len(os.Args) != 2 {
			err = errors.New("usage: hrn a2a [serve RUN_ID | ask [SSH_ALIAS] | review-peer]")
		} else {
			err = a2aLocal(os.Getenv("HRN_A2A_TOKEN"), os.Stdin, os.Stdout)
		}
	case "exec":
		code, err = cmdExec(os.Args[2:])
	case "backends":
		err = cmdBackends(os.Args[2:])
		if err == nil && len(os.Args) == 2 {
			noteNewRelease(os.Stderr, atTerminal(os.Stdout, os.Stderr), releaseNotice())
		}
	case "remote":
		err = runRemote(os.Args[2:], os.Stdout)
	case "knowledge":
		code, err = cmdKnowledge(os.Args[2:], os.Stdout)
	case "retrieval":
		err = runRetrieval(os.Args[2:], os.Stdout)
		if err != nil && len(os.Args) > 2 && os.Args[2] == "pack" {
			packDiagnostic(err)
			code, err = 1, nil
		}
	case "runs":
		err = cmdRuns(os.Args[2:])
	case "show":
		code, err = cmdShow(os.Args[2:])
	case "flow":
		err = cmdFlow(os.Args[2:])
	case "guard-hook":
		os.Exit(tools.GuardHook(os.Stdin, os.Stdout, agent.GuardHookRule))
	case "gate-tools":
		err = cmdGateTools(os.Args[2:])
	case "mcp":
		err = cmdMCP(os.Args[2:])
	case "cooperate":
		code, err = cmdCooperate(os.Args[2:])
	case "batch":
		code, err = cmdBatch(os.Args[2:])
	case "eval":
		code, err = cmdEval(os.Args[2:])
	case "route":
		code, err = cmdRoute(os.Args[2:])
	case "report":
		err = cmdReport(os.Args[2:])
	case "watch":
		err = cmdWatch(os.Args[2:])
	case "bot":
		err = cmdBot(os.Args[2:])
	case "gc":
		code, err = cmdGC(os.Args[2:])
	case "ws":
		code, err = cmdWS(os.Args[2:])
	case "plugin":
		code, err = cmdPlugin(os.Args[2:])
	case "scripts":
		code, err = cmdScripts(os.Args[2:])
	case "update":
		code, err = cmdUpdate(os.Args[2:])
	case "version", "--version", "-V":
		info, _ := debug.ReadBuildInfo()
		fmt.Println(versionLine(info))
		noteNewRelease(os.Stderr, atTerminal(os.Stdout, os.Stderr), releaseNotice())
	case "-h", "--help", "help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "hrn:", err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}

func cmdRun(args []string) (int, error) {
	return cmdRunContext(context.Background(), args)
}

func cmdRunContext(parent context.Context, args []string) (int, error) {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	var backend, dir string
	var jsonOut, thinking bool
	// Keep the mode default local to this command rather than the shared options.
	opts := agent.Options{Mode: agent.ModeAsk}
	agent.BindFlags(fs, &opts)
	fs.StringVar(&opts.Model, "m", "", "")
	for _, name := range []string{"b", "backend"} {
		fs.StringVar(&backend, name, "", "")
	}
	for _, name := range []string{"C", "dir"} {
		fs.StringVar(&dir, name, ".", "")
	}
	fs.BoolVar(&jsonOut, "json", false, "")
	fs.BoolVar(&thinking, "thinking", false, "")
	outputFile := fs.String("output-schema", "", "JSON schema for the final answer")
	account := fs.String("account", "", "named account for the selected backend")
	continueID := fs.String("continue", "", "")
	fresh := fs.Bool("fresh", false, "")
	retrievalRefresh := fs.Bool("retrieval-refresh", false, "")
	resume := fs.Bool("resume", false, "")
	declared := fs.String("purpose", "", "")
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	if err := fs.Parse(args); err != nil {
		return 2, nil
	}
	layers, err := cliBackendLayers(os.Stderr)
	if err != nil {
		return 2, fmt.Errorf("run: %w", err)
	}
	preference := layers.Effective
	if err := preference.Check(backend); err != nil {
		return 2, fmt.Errorf("run: %w", err)
	}

	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	var schema json.RawMessage
	if set["output-schema"] {
		f, err := os.Open(*outputFile)
		if err != nil {
			return 2, fmt.Errorf("run: --output-schema: %w", err)
		}
		schema, err = io.ReadAll(io.LimitReader(f, agent.MaxOutputSchemaBytes+1))
		f.Close()
		if err != nil {
			return 2, fmt.Errorf("run: --output-schema: %w", err)
		}
		if err := agent.ValidateOutputSchema(schema); err != nil {
			return 2, fmt.Errorf("run: --output-schema: %w", err)
		}
	}
	if set["account"] && *account == "" {
		return 2, errors.New("run: --account wants an account name")
	}
	if set["purpose"] && !purpose.Valid(*declared) {
		return 2, fmt.Errorf("run: --purpose %s: one of %s", *declared, strings.Join(purpose.Declarable(), ", "))
	}
	if *fresh && *continueID == "" {
		return 2, errors.New("run: --fresh needs --continue: it starts a new session handed an earlier run over")
	}

	if *retrievalRefresh && *continueID == "" {
		return 2, errors.New("run: --retrieval-refresh needs --continue")
	}
	if *resume && *continueID == "" {
		return 2, errors.New("run: --resume needs --continue")
	}
	if *resume && *fresh {
		return 2, errors.New("run: --resume and --fresh cannot be combined")
	}

	// Resolve replacement before continuation planning; the requested model belongs to the original backend.
	var routed string
	plan := followup.Plan{Account: *account}
	// One bound for the wait before the start and the wait after a limited result together.
	waits := followup.NewBudget(time.Duration(opts.WaitLimit))
	if *continueID != "" {
		req := followup.Request{RunID: *continueID, Backend: backend, Account: *account, Retrieval: opts.Retrieval, RetrievalRevision: opts.RetrievalRevision, RetrievalTenant: opts.RetrievalTenant, RetrievalProject: opts.RetrievalProject, RetrievalVersion: opts.RetrievalVersion, RetrievalRefresh: *retrievalRefresh, Fresh: *fresh, Resume: *resume || (set["fresh"] && !*fresh)}
		if set["m"] || set["model"] {
			req.Model = opts.Model // the limit check weighs the model this run asks for
		}
		chosen, reason, scope, err := followup.ChooseContinuation(req, opts.NoSwitch, "--fresh")
		if err != nil {
			return 2, err
		}
		if scope.Backend != "" {
			if err := agent.ValidateOptions(agent.Options{WaitLimit: opts.WaitLimit}); err != nil {
				return 2, err
			}
			waited, err := waitToStart(parent, scope, reason, waits)
			if err != nil {
				return 1, err
			}
			if !waited.ok {
				return 2, fmt.Errorf("run: %s; not started: a --wait-limit past the reset waits for it", waited.note)
			}
			reason = waited.note
		}
		if chosen != backend {
			opts.Model = ""
		}
		req.Backend, routed = chosen, reason
		if set["C"] || set["dir"] {
			req.Dir = dir
		}
		if set["m"] || set["model"] {
			req.Model = opts.Model
		}
		if plan, err = followup.Make(req); err != nil {
			return 2, err
		}
		defer plan.Release()
		backend, dir, opts.Model = plan.Backend, plan.Dir, plan.Model
		plan.ApplyRetrieval(&opts)
		// The inherited backend is refused here, before a prompt is read from stdin.
		if err := preference.Check(backend); err != nil {
			return 2, fmt.Errorf("run: %w", err)
		}
		if !set["mode"] && plan.Prev.Task.Mode != "" {
			opts.Mode = plan.Prev.Task.Mode
		}
	}

	if err := agent.ValidateOptions(opts); err != nil {
		return 2, err
	}
	if err := agent.CheckCompactWindow(backend, opts.CompactWindow); err != nil {
		return 2, err
	}
	ws, err := tools.NewWorkspace(dir)
	if err != nil {
		return 2, fmt.Errorf("-C %s: %w", dir, err)
	}
	absDir := ws.Root

	promptFromStdin := fs.NArg() == 0 || (fs.NArg() == 1 && fs.Arg(0) == "-")
	var prompt string
	if promptFromStdin {
		if isTerminal(os.Stdin) {
			fmt.Fprintln(os.Stderr, "Enter the task, then Ctrl+Z Enter (Windows) or Ctrl+D:")
		}
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return 1, err
		}
		prompt = string(data)
	} else {
		prompt = strings.Join(fs.Args(), " ")
	}
	if strings.TrimSpace(prompt) == "" {
		return 2, errors.New("empty prompt")
	}

	routedBy, routeNote, err := resolve.RouteWithNote(&opts, *declared, prompt, &backend, runlog.Home())
	if err != nil {
		return 2, err
	}
	if *continueID != "" {
		routeNote = agent.ContinuationNote(*continueID, routed)
	}
	if !opts.NoSwitch && *account == "" && *continueID == "" {
		meant := backend
		var bothOut bool
		backend, routed, bothOut = followup.ChooseWaiting(backend, opts.Retrieval, opts.Model)
		// Only its own limit makes a run with retrieval on both out, and it could not carry on elsewhere either.
		pinned := bothOut && followup.RetrievalOn(opts.Retrieval)
		if bothOut && opts.WaitLimit > 0 {
			waited, err := waitToStart(parent, followup.WaitScope{Backend: meant, Model: opts.Model, Partner: !pinned}, routed, waits)
			if err != nil {
				return 1, err
			}
			routed = waited.note
			if waited.ok {
				backend, pinned = waited.backend, false
			}
		}
		if pinned {
			return 2, fmt.Errorf("run: %s; not started: a --wait-limit past the reset waits for it, or --no-switch starts it there anyway", routed)
		}
		if backend != meant {
			if routedBy != nil {
				opts.Effort = "" // the row measured the limited backend, not its partner
			}
			opts.Model, routedBy, routeNote = "", nil, routed
		}
	}
	if backend == "" {
		backend = resolve.DefaultBackendNameIn(runlog.Home())
		if routedBy == nil {
			routeNote = agent.WithDefault(routeNote, backend)
		}
	}
	if err := preference.Check(backend); err != nil {
		return 2, fmt.Errorf("run: %w", err)
	}
	plan.Model = opts.Model
	b, err := plan.BackendFor(backend)
	if err != nil {
		return 2, err
	}
	if err := agent.CheckCompactWindow(backend, opts.CompactWindow); err != nil {
		return 2, err
	}

	if *declared == "" {
		*declared = purpose.Declared(prompt)
	}
	if *declared == "" {
		*declared = purpose.Inherited(plan.Prev.Task.Purpose, plan.Prev.Task.Prompt)
	}
	task := agent.Task{OutputSchema: schema, Prompt: prompt, Purpose: *declared, Dir: absDir, Options: opts, Knowledge: remote.SearcherFromEnv}
	turnDefault := resolve.ApplyTurnDefault(&task, backend)
	if task.MCP, err = mcp.ConfigPaths(opts.MCP); err != nil {
		return 2, err
	}
	stdin := bufio.NewReader(os.Stdin)
	if !promptFromStdin && isTerminal(os.Stdin) {
		task.Approve = func(req agent.ApprovalRequest) bool {
			fmt.Fprint(os.Stderr, approvalPrompt(req))
			line, _ := stdin.ReadString('\n')
			return strings.EqualFold(strings.TrimSpace(line), "y")
		}
	}

	routeNote = plan.RetrievalNote(routeNote)
	setup := agent.ResolveBackendSetup(b, &task)
	rec, err := runlog.CreateRouted(backend, task, setup, *continueID, plan.Route(), routedBy, routeNote)
	if err != nil {
		return 1, fmt.Errorf("creating run record: %w", err)
	}
	task.RunDir = rec.Dir()

	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	issue, err := takeRunIssue(ctx, opts, absDir, rec.ID(), backend)
	if err != nil {
		if cerr := rec.Close(agent.Result{Status: agent.StatusError, Error: err.Error()}); cerr != nil {
			fmt.Fprintln(os.Stderr, "hrn: "+runlog.CloseMessage(cerr))
		}
		return 2, err
	}
	defer releaseRunIssue(ctx, issue, "run "+rec.ID()+" ended")

	var show func(agent.Event)
	var r *renderer
	if jsonOut {
		enc := json.NewEncoder(os.Stdout)
		show = func(e agent.Event) {
			if !e.Partial {
				if e.Time.IsZero() {
					e.Time = time.Now()
				}
				_ = enc.Encode(e)
			}
		}
	} else {
		r = newRenderer(thinking)
		show = r.Event
	}
	emit := func(e agent.Event) { rec.Event(e); show(e) }

	if routed != "" {
		emit(agent.Event{Time: time.Now(), Kind: agent.EventInfo, Text: routed})
	}
	if turnDefault {
		emit(agent.Event{Time: time.Now(), Kind: agent.EventInfo, Text: resolve.TurnDefaultInfo})
	}
	if warning := plan.ContextWarning(); jsonOut && warning != "" {
		fmt.Fprintln(os.Stderr, warning)
	}
	plan.Apply(&task, rec.Dir(), emit)
	res := agent.Run(ctx, b, task, emit)
	if err := rec.Close(res); err != nil {
		fmt.Fprintln(os.Stderr, "hrn: "+runlog.CloseMessage(err))
	}
	finished := func(id string, res agent.Result) {
		if jsonOut {
			_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"run_id": id, "result": res})
		} else {
			r.Summary(id, res)
		}
	}
	finished(rec.ID(), res)

	// Switch only once to prevent two limited backends from handing work back indefinitely.
	var next *followup.CarryOn
	var why string
	if ctx.Err() == nil {
		next, why, err = followup.After(rec.ID(), backend, task, res, followup.Waits{Budget: waits, KeepAccount: *account != ""})
	} else if err := followup.Note(backend, res, task.Model); err != nil {
		fmt.Fprintln(os.Stderr, "hrn: the limit was not remembered:", err)
	}
	if next != nil && next.Waiting != "" {
		// The limited run's record is closed: the wait is shown now and recorded on the carry-on.
		show(agent.Event{Time: time.Now(), Kind: agent.EventInfo, Text: next.Waiting})
		if werr := next.Wait(ctx); werr != nil {
			next, why = nil, "not carried on: "+werr.Error()
		}
	}
	switch {
	case err != nil:
		fmt.Fprintln(os.Stderr, "hrn:", err)
	case next == nil && why != "":
		fmt.Fprintln(os.Stderr, "hrn:", why)
	case next != nil:
		defer next.Plan.Release()
		if turnDefault {
			next.Task.MaxTurns = 0
		}
		if next.Task.Purpose == "" {
			next.Task.Purpose = purpose.Inherited(task.Purpose, prompt)
		}
		nextDefault := resolve.ApplyTurnDefault(&next.Task, next.To)
		nb, err := next.Plan.BackendFor(next.To)
		if err != nil {
			return 1, err
		}
		setup := agent.ResolveBackendSetup(nb, &next.Task)
		nrec, err := runlog.CreateContinuingRoute(next.To, next.Task, setup, rec.ID(), next.Route())
		if err != nil {
			return 1, fmt.Errorf("creating run record: %w", err)
		}
		next.Task.RunDir = nrec.Dir()
		rec = nrec // the renderer and the encoder write to the new record now
		emit(agent.Event{Time: time.Now(), Kind: agent.EventInfo, Text: next.Why})
		if nextDefault {
			emit(agent.Event{Time: time.Now(), Kind: agent.EventInfo, Text: resolve.TurnDefaultInfo})
		}
		next.Task.Knowledge = remote.SearcherFromEnv
		next.Plan.Apply(&next.Task, nrec.Dir(), emit)
		res = agent.Run(ctx, nb, next.Task, emit)
		if err := nrec.Close(res); err != nil {
			fmt.Fprintln(os.Stderr, "hrn: "+runlog.CloseMessage(err))
		}
		// Limited too: remembered, so the next run does not try it first.
		if err := followup.Note(next.To, res, next.Task.Model); err != nil {
			fmt.Fprintln(os.Stderr, "hrn: the limit was not remembered:", err)
		}
		finished(nrec.ID(), res)
	}
	if res.Status != agent.StatusOK {
		return 1, nil
	}
	return 0, nil
}

type waitedStart struct {
	ok            bool
	backend, note string
}

// waitToStart uses the same reset scope and budget as the caller's limit decision.
func waitToStart(parent context.Context, scope followup.WaitScope, why string, waits *followup.Budget) (waitedStart, error) {
	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	meant := scope.Backend
	if meant == "" {
		scope.Backend = resolve.DefaultBackendNameIn(runlog.Home())
	}
	r, err := followup.WaitFor(ctx, scope, nil, waits, func(r followup.Reset) {
		fmt.Fprintf(os.Stderr, "hrn: %s; waiting for %s\n", why, r)
	})
	switch {
	case err == nil:
		b := r.Backend
		if meant == "" && b == scope.Backend {
			b = "" // still the default, not a switch
		}
		return waitedStart{true, b, fmt.Sprintf("%s; waited for %s", why, r)}, nil
	case ctx.Err() != nil:
		return waitedStart{}, errors.New("run: canceled while waiting for a usage limit to reset")
	case errors.Is(err, followup.ErrChanged):
		return waitedStart{}, fmt.Errorf("run: %w", err)
	}
	return waitedStart{note: why + "; not waiting: " + err.Error()}, nil
}

var backendNoticeOnce sync.Once

func cliBackendLayers(stderr io.Writer) (resolve.Layers, error) {
	layers, err := resolve.BackendLayers(runlog.Home())
	if notice := layers.Notice(); notice != "" {
		backendNoticeOnce.Do(func() { fmt.Fprintln(stderr, notice) })
	}
	return layers, err
}

// keepInvalidPreferences copies a file that reads but does not load, so replacing it loses nothing.
func keepInvalidPreferences(action, home string, loadErr error) (kept string, err error) {
	// A failed read may pass, and the file may hold valid settings.
	var read *os.PathError
	if errors.As(loadErr, &read) {
		return "", fmt.Errorf("backends %s: the saved preferences could not be read, so nothing was changed: %w", action, loadErr)
	}
	data, err := prefs.Raw(home)
	if err != nil {
		return "", fmt.Errorf("backends %s: the saved preferences could not be read, so nothing was changed: %w", action, err)
	}
	kept = filepath.Join(home, "backends.unreadable.json")
	if err := os.WriteFile(kept, data, 0o600); err != nil {
		return "", fmt.Errorf("backends %s: the saved preferences are not valid and could not be kept, so nothing was changed: %w", action, err)
	}
	return kept, nil
}

func noteKeptPreferences(kept string, loadErr error) {
	if kept != "" {
		fmt.Fprintf(os.Stderr, "hrn: %v; the old text is kept in %s, and the work map and plugin settings in it are not carried over\n", loadErr, kept)
	}
}

func cmdBackends(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "set":
			fs := flag.NewFlagSet("backends set", flag.ContinueOnError)
			only := fs.String("only", "", "comma-separated enabled backends, in preference order")
			def := fs.String("default", "", "default backend, from --only")
			localAPI := fs.String("local-api", "", "loopback or private-network api URL, the last carry-on partner; needs api in --only")
			billing := fs.String("billing", "", "automatic carry-on billing policy: plan or metered")
			maxCost := fs.Float64("max-cost", 0, "cost ceiling in USD for api runs; needs --billing metered")

			var accountFlags []string
			fs.Func("account", "named CLI account, BACKEND=NAME:PATH (repeatable)", func(raw string) error {
				accountFlags = append(accountFlags, raw)
				return nil
			})
			reserve := fs.Int("account-reserve", 10, "minimum percent left for automatic account selection")
			provider := fs.String("provider", "", "claude provider: claude=plan|bedrock|vertex|foundry|gateway")
			if err := fs.Parse(args[1:]); err != nil {
				return err
			}
			const setUsage = "usage: hrn backends set --only claude,codex [--default claude] [--local-api URL] [--billing plan|metered] [--max-cost USD] [--provider NAME=TARGET] [--account BACKEND=NAME:PATH]... [--account-reserve N]"
			set := map[string]bool{}
			fs.Visit(func(f *flag.Flag) {
				set[f.Name] = true
			})
			if fs.NArg() != 0 || set["only"] && *only == "" {
				return errors.New(setUsage)
			}
			org, err := prefs.LoadOrg()
			if err != nil {
				return err
			}
			if *only == "" && !org.Locks("enabled") {
				return errors.New(setUsage)
			}
			if set["max-cost"] && (*maxCost <= 0 || math.IsNaN(*maxCost) || math.IsInf(*maxCost, 0)) {
				return errors.New("backends set: --max-cost wants a positive amount")
			}
			if set["max-cost"] && *billing != "metered" {
				return errors.New("backends set: --max-cost needs --billing metered")
			}
			p, loadErr := org.LoadUser(runlog.Home())
			p.EnabledNames = nil
			p.DefaultName = *def
			p.LocalAPI = *localAPI
			p.Billing, p.BillingMaxCostUSD = *billing, *maxCost

			p.Providers = nil
			p.Accounts, p.AccountReservePercent = nil, nil
			if set["account-reserve"] {
				p.AccountReservePercent = reserve
			}
			if len(accountFlags) > 0 {
				p.Accounts = map[string][]prefs.Account{}
				for _, raw := range accountFlags {
					a, backend, err := parseBackendAccount(raw)
					if err != nil {
						return err
					}
					p.Accounts[backend] = append(p.Accounts[backend], a)
				}
			}
			if set["provider"] {
				name, target, ok := strings.Cut(*provider, "=")
				if !ok || name == "" {
					return errors.New("backends set: --provider wants NAME=TARGET")
				}
				p.Providers = map[string]prefs.Provider{name: {Target: target}}
			}
			if *only != "" {
				for _, name := range strings.Split(*only, ",") {
					p.EnabledNames = append(p.EnabledNames, strings.TrimSpace(name))
				}
			}
			effective := p
			if org.Exists() {
				var ignored []string
				effective, ignored, err = prefs.Merge(org, p)
				explicitClears := map[string]bool{
					"default":   set["default"] && p.DefaultName == "" && org.DefaultName != "",
					"billing":   set["billing"] && p.Billing == "" && org.Billing != "",
					"local_api": set["local-api"] && p.LocalAPI == "" && org.LocalAPI != "",
				}
				for _, field := range []string{"enabled", "default", "billing", "providers", "accounts", "local_api"} {
					if slices.Contains(ignored, field) || org.Locks(field) && explicitClears[field] {
						return fmt.Errorf("backends set: %s is set by the organisation", field)
					}
				}
				if err != nil {
					return err
				}
			}
			for _, name := range p.EnabledNames {
				if _, err := agent.Get(name); err != nil {
					return err
				}
			}
			if *def != "" {
				if _, err := agent.Get(*def); err != nil {
					return err
				}
			}
			if *localAPI != "" && !slices.Contains(effective.EnabledNames, "api") {
				return errors.New("backends set: --local-api needs api in --only")
			}
			kept := ""
			if loadErr != nil {
				if kept, err = keepInvalidPreferences("set", runlog.Home(), loadErr); err != nil {
					return err
				}
			}
			if err := org.SaveUser(runlog.Home(), p); err != nil {
				return err
			}
			noteKeptPreferences(kept, loadErr)
		case "reset":
			if len(args) != 1 {
				return errors.New("usage: hrn backends reset")
			}
			p, loadErr := prefs.LoadForReset(runlog.Home())
			if loadErr != nil || (len(p.WorkMapRepos) == 0 && p.WorkMapGitHub == nil && p.WorkMapSessions == nil && p.Plugins == nil) {
				kept := ""
				if loadErr != nil {
					var err error
					if kept, err = keepInvalidPreferences("reset", runlog.Home(), loadErr); err != nil {
						return err
					}
				}
				if err := os.Remove(filepath.Join(runlog.Home(), "backends.json")); err != nil && !os.IsNotExist(err) {
					return err
				}
				noteKeptPreferences(kept, loadErr)
			} else {
				p.EnabledNames = nil
				p.DefaultName = ""
				p.LocalAPI = ""
				p.Billing, p.BillingMaxCostUSD = "", 0
				p.Providers = nil
				p.Accounts, p.AccountReservePercent = nil, nil
				if err := prefs.Save(runlog.Home(), p); err != nil {
					return err
				}
			}
		default:
			return errors.New("usage: hrn backends [set --only NAMES [--default NAME] [--local-api URL] [--billing plan|metered] [--max-cost USD] [--provider NAME=TARGET] [--account BACKEND=NAME:PATH]... [--account-reserve N] | reset]")
		}
	}
	layers, err := cliBackendLayers(os.Stderr)
	if err != nil {
		return err
	}
	p := layers.Effective
	if line := p.BillingSummary(); line != "" {
		fmt.Println(line)
	}
	def := p.Default()
	if def == "" {
		def = resolve.DefaultBackendNameIn(runlog.Home())
	}
	now := time.Now()
	for _, name := range agent.Names() {
		state := "disabled"
		if p.Enabled(name) {
			state = "enabled"
		}
		if name == def {
			state += " (default)"
		}
		provider := ""
		if target := p.ProviderTarget(name); target != "" {
			provider = " (provider: " + target + ")"
		}
		src, err := followup.Detect(name)
		if err != nil {
			fmt.Printf("  ✗ %-9s %s: %s%s\n", name, state, err, provider)
		} else {
			fmt.Printf("  ✓ %-9s %s: %s%s\n", name, state, src, provider)

			if len(p.AccountsFor(name)) == 0 {
				if q := quota.For(name, now).String(now); q != "" {
					fmt.Printf("    %-9s %s\n", "", q)
				}
			}
		}

		if accounts := p.AccountsFor(name); len(accounts) > 0 {
			for _, a := range accounts {
				line, _, _ := followup.AccountStatus(name, a, now)
				fmt.Println("    " + line)
			}
		} else if s := limits.Status(name, now); s != "" {
			fmt.Printf("    %-9s %s\n", "", s)
		}
		for _, limit := range limits.ModelLimits(name, now) {
			fmt.Printf("    %-9s %s\n", "", limit)
		}
	}
	for _, line := range layers.OrganisationLines() {
		fmt.Println(line)
	}
	return nil
}

func parseBackendAccount(raw string) (prefs.Account, string, error) {
	backend, spec, ok := strings.Cut(raw, "=")
	name, home, split := strings.Cut(spec, ":")
	if !ok || !split || backend == "" || name == "" || home == "" {
		return prefs.Account{}, "", errors.New("backends set: --account wants BACKEND=NAME:PATH")
	}
	return prefs.Account{Name: name, Home: home}, backend, nil
}

func cmdRuns(args []string) error {
	if len(args) > 0 && args[0] == "prune" {
		return cmdPrune(args[1:])
	}
	fs := flag.NewFlagSet("runs", flag.ContinueOnError)
	n := fs.Int("n", 20, "")
	jsonOut := fs.Bool("json", false, "")
	repo := fs.String("repo", "", "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	// flag stops at the first word that is not a flag, so a misplaced one would be dropped without a word.
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q: hrn runs takes flags only", fs.Arg(0))
	}
	repoSet := false
	fs.Visit(func(f *flag.Flag) { repoSet = repoSet || f.Name == "repo" })
	if repoSet && !game.RepoName(*repo) {
		return fmt.Errorf("--repo wants OWNER/NAME, got %q", *repo)
	}
	if repoSet && !*jsonOut {
		return errors.New("--repo needs --json")
	}
	var recs []runlog.Record
	var err error
	if repoSet {
		want := "github.com/" + *repo
		since := time.Now().Add(-runsRepoWindow)
		// Listing every record takes tens of seconds on a large home, so one repository's runs come from recent folders only.
		recs, err = runlog.ListMatching(since, *n, func(r runlog.Record) bool { return strings.EqualFold(r.Repo, want) && !r.Started.Before(since) })
	} else {
		recs, err = runlog.List(*n)
	}
	if err != nil {
		return err
	}
	if *jsonOut {
		return printRunsJSON(os.Stdout, recs)
	}
	if len(recs) == 0 {
		fmt.Println("no runs yet")
		return nil
	}
	for _, rec := range recs {
		status := string(rec.Result.Status)
		if !rec.Done {
			status = "running?"
		}
		fmt.Printf("%s  %-8s %-9s %7s  %s\n", rec.ID, printable(rec.Backend), status,
			rec.Result.Duration.Round(time.Second), printable(tools.OneLine(mask.Text(rec.Task.Prompt), 70)))
	}
	return nil
}

// runsRepoWindow is how far back hrn runs --repo looks.
const runsRepoWindow = 14 * 24 * time.Hour

type runJSON struct {
	ID         string    `json:"id"`
	Backend    string    `json:"backend"`
	Status     string    `json:"status"`
	Started    time.Time `json:"started"`
	DurationMS int64     `json:"duration_ms"`
	Repo       string    `json:"repo"`
	Branch     string    `json:"branch"`
}

// printRunsJSON prints runs without their prompts or answers.
func printRunsJSON(w io.Writer, recs []runlog.Record) error {
	runs := []runJSON{}
	for _, rec := range recs {
		r := runJSON{ID: rec.ID, Backend: rec.Backend, Status: "running", Started: rec.Started, Repo: rec.Repo, Branch: rec.Branch}
		if rec.Done {
			r.Status, r.DurationMS = string(rec.Result.Status), rec.Result.Duration.Milliseconds()
		}
		runs = append(runs, r)
	}
	return json.NewEncoder(w).Encode(runsDocument{runsVersion, runs})
}

func cmdShow(args []string) (int, error) {
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "")
	follow := fs.Bool("follow", false, "")
	fs.BoolVar(follow, "f", false, "")
	usageOnly := fs.Bool("usage", false, "")
	if err := fs.Parse(args); err != nil {
		return 1, err
	}
	if *jsonOut && *follow {
		return 1, errors.New("--follow prints the run as it happens and does not combine with --json")
	}
	if *usageOnly && *follow {
		return 1, errors.New("--usage prints a recorded run's turns and does not combine with --follow")
	}
	if fs.NArg() != 1 {
		return 1, errors.New("usage: hrn show [--json | -f | --usage] <run-id>")
	}
	id := fs.Arg(0)
	if *usageOnly {
		return showUsage(id, *jsonOut)
	}
	if *follow {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		defer stop()
		err := followRun(ctx, newRenderer(true), id, 250*time.Millisecond)
		return showFailure(id, err), err
	}
	rec, err := runlog.Load(id)
	if err != nil {
		return showFailure(id, err), err
	}
	events, err := runlog.Events(id)
	if err != nil {
		return showFailure(id, err), err
	}
	if *jsonOut {
		return 0, printShowJSON(os.Stdout, rec, events)
	}
	r := newRenderer(true)
	showHeader(r, rec)
	for _, e := range events {
		r.Event(e)
	}
	if rec.Done {
		r.Summary(rec.ID, rec.Result)
		for _, f := range rec.Result.RefusalFlags {
			r.Line(printable(mask.Text(fmt.Sprintf("refusal flag (%s): refused %s: %s ... later %s", f.Kind, f.Rule, f.Refused, f.Later))))
		}
	}
	return 0, nil
}

// showFailure is hrn show's exit code for a run it could not read: 4 when there is no such run,
// 3 when its folder is there but its record is not readable, 1 when the fault may be hrn's own store.
func showFailure(id string, err error) int {
	if err == nil {
		return 0
	}
	if _, homeErr := runlog.ResolveHome(); homeErr != nil || errors.Is(err, runlog.ErrInvalidID) {
		return 1
	}
	info, statErr := os.Stat(filepath.Join(runlog.Root(), id))
	switch {
	case errors.Is(statErr, os.ErrNotExist):
		// A missing or unreadable runs folder makes every run look missing.
		if !canList(runlog.Root()) {
			return 1
		}
		return 4
	case statErr != nil || !info.IsDir():
		return 1
	}
	return 3
}

func canList(dir string) bool {
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer f.Close()
	_, err = f.Readdirnames(1)
	return err == nil || errors.Is(err, io.EOF)
}

func showUsage(id string, jsonOut bool) (int, error) {
	rec, err := runlog.Load(id)
	if err != nil {
		return showFailure(id, err), err
	}
	turns, err := runlog.TurnsOf(id)
	if err != nil {
		return showFailure(id, err), err
	}
	if jsonOut {
		return 0, printUsageJSON(os.Stdout, turns)
	}
	if len(turns) == 0 {
		fmt.Printf("run %s recorded no per-turn usage: the %s backend writes none, or the run is older than the usage events\n",
			rec.ID, printable(rec.Backend))
		return 0, nil
	}
	rows := [][]string{{"turn", "time", "model", "input", "output", "cache read", "cache write", "context", "cache read so far"}}
	notes := []string{""}
	var contexts []float64
	var peak int64
	for _, t := range turns {
		note := ""
		switch t.Compaction {
		case runlog.CompactionRecorded:
			note = "compacted"
			if t.Trigger != "" {
				note += " (" + printable(t.Trigger) + ")"
			}
			if t.CompactedFrom > 0 {
				note += fmt.Sprintf(" from %d", t.CompactedFrom)
			}
		case runlog.CompactionProbable:
			note = "probably compacted"
		}
		clock := "-"
		if !t.Time.IsZero() {
			clock = t.Time.Local().Format("15:04:05")
		}
		model := printable(t.Model)
		if model == "" {
			model = "-"
		}
		rows = append(rows, []string{strconv.Itoa(t.N), clock, model, fmt.Sprint(t.InputTokens), fmt.Sprint(t.OutputTokens),
			fmt.Sprint(t.CacheRead), fmt.Sprint(t.CacheWrite), fmt.Sprint(t.ContextTokens), fmt.Sprint(t.CacheReadSoFar)})
		notes = append(notes, note)
		contexts = append(contexts, float64(t.ContextTokens))
		peak = max(peak, t.ContextTokens)
	}
	for i, line := range strings.Split(strings.TrimSuffix(table(rows, 3), "\n"), "\n") {
		if notes[i] != "" {
			line += "  " + notes[i]
		}
		fmt.Println(line)
	}
	fmt.Printf("%d turns · median context %s · peak %d · %d cache read\n",
		len(turns), report.Number(report.Median(contexts)), peak, turns[len(turns)-1].CacheReadSoFar)
	return 0, nil
}

func showHeader(r *renderer, rec runlog.Record) {
	head := fmt.Sprintf("%s · %s · mode %s", rec.Backend, rec.Task.Dir, rec.Task.Mode)
	if rec.Continues != "" {
		head += " · continues " + rec.Continues
	}
	if rec.ContinueRoute != "" {
		head += " | " + rec.ContinueRoute
	}
	if rec.Result.Session != "" {
		head += " · session " + rec.Result.Session
	}
	head = printable(head)
	r.Line(r.c(bold, printable(tools.OneLine(mask.Text(rec.Task.Prompt), 200))))
	r.Line(head)
	if rec.RouteNote != "" {
		r.Line(printable(mask.Text(rec.RouteNote)))
	}
	if rec.RecordError != "" {
		r.Line("run record incomplete: " + printable(strings.Join(strings.Fields(rec.RecordError), " ")))
	}
	r.Line("")
}

// Reserve stdout exclusively for MCP frames to avoid corrupting the protocol.
func cmdMCP(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	dir := fs.String("dir", ".", "")
	// Only the operator may lift the calling agent's guard, never a tool call.
	dangerous := fs.Bool("allow-dangerous-runs", false, "")
	profile := fs.String("retrieval-profile", "", "Project-scoped retrieval profile JSON (no credentials).")
	httpAddr := fs.String("http", "", "")
	tokenFile := fs.String("token-file", "", "")
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return errors.New("invalid arguments")
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q; the workspace is set with --dir", fs.Arg(0))
	}
	if *profile != "" && *dangerous {
		return fmt.Errorf("--retrieval-profile cannot be combined with --allow-dangerous-runs")
	}
	if *httpAddr == "" && *tokenFile != "" {
		return errors.New("--token-file needs --http")
	}
	if *httpAddr != "" && *tokenFile == "" {
		return errors.New("--http needs --token-file: every request must carry its token")
	}
	// A server every session shares never lifts the calling agent's guard.
	if *httpAddr != "" && *dangerous {
		return errors.New("--http cannot be combined with --allow-dangerous-runs")
	}
	var token string
	if *httpAddr != "" {
		var err error
		if token, err = mcp.ReadTokenFile(*tokenFile); err != nil {
			return err
		}
	}
	newServer := hrnmcp.NewServer
	if *dangerous {
		newServer = hrnmcp.NewDangerousServer
	}
	ws, err := tools.NewWorkspace(*dir)
	if err != nil {
		return fmt.Errorf("--dir %s: %w", *dir, err)
	}
	abs := ws.Root
	server := newServer(abs)
	if *profile != "" {
		server, err = hrnmcp.NewProjectServer(abs, *profile)
		if err != nil {
			return err
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if *httpAddr != "" {
		ln, err := listenLoopback(*httpAddr)
		if err != nil {
			return err
		}
		return serveMCPHTTP(ctx, server, ln, token, abs)
	}
	fmt.Fprintln(os.Stderr, "hrn mcp: serving on stdio, workspace", abs)
	if err := server.Serve(ctx, os.Stdin, os.Stdout); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

// cmdGateTools serves a gated run's command tools to its CLI; hrn starts it, once per run.
func cmdGateTools(args []string) error {
	ws, policySum, err := gateToolsWorkspace(args)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	ws.RunContext = ctx
	if err := tools.NewGateServer(ws, agent.Version, ws.ShapeTools, policySum).Serve(ctx, os.Stdin, os.Stdout); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

func gateToolsWorkspace(args []string) (*tools.Workspace, string, error) {
	fs := flag.NewFlagSet("gate-tools", flag.ContinueOnError)
	dir := fs.String("dir", ".", "")
	gate := fs.String("gate", "", "")
	policy := fs.String("policy", "", "")
	policySum := fs.String("policy-sha256", "", "")
	runDir := fs.String("run-dir", "", "")
	dangerous := fs.Bool("allow-dangerous", false, "")
	shape := fs.Bool("shape-tools", false, "")
	if err := fs.Parse(args); err != nil {
		return nil, "", errors.New("invalid arguments")
	}
	if *gate == "" || *policy == "" || *policySum == "" {
		return nil, "", errors.New("--gate, --policy and --policy-sha256 are required; hrn starts this server for a run")
	}
	if sum, err := tools.GatePolicySum(*policy); err != nil || sum != *policySum {
		return nil, "", fmt.Errorf("--policy %s: the file does not match --policy-sha256", *policy)
	}
	ws, err := tools.NewWorkspace(*dir)
	if err != nil {
		return nil, "", fmt.Errorf("--dir %s: %w", *dir, err)
	}
	ws.Gate, ws.GatePolicy = *gate, *policy
	ws.RunDir, ws.AllowDangerous, ws.ShapeTools = *runDir, *dangerous, *shape
	return ws, *policySum, nil
}

func cmdEval(args []string) (int, error) {
	if len(args) >= 1 && args[0] == "list" {
		fs := flag.NewFlagSet("eval list", flag.ContinueOnError)
		n := fs.Int("n", 20, "")
		if err := fs.Parse(args[1:]); err != nil {
			return 2, err
		}
		if fs.NArg() > 0 {
			return 2, errors.New("usage: hrn eval list [-n N]")
		}
		return 0, listEvals(os.Stdout, *n)
	}
	if len(args) >= 1 && args[0] == "diff" {
		fs := flag.NewFlagSet("eval diff", flag.ContinueOnError)
		jsonOut := fs.Bool("json", false, "")
		if err := fs.Parse(args[1:]); err != nil {
			return 2, err
		}
		if fs.NArg() != 2 {
			return 2, errors.New("usage: hrn eval diff [--json] <eval-id> <eval-id>")
		}
		a, err := eval.LoadRecord(fs.Arg(0))
		if err != nil {
			return 1, err
		}
		b, err := eval.LoadRecord(fs.Arg(1))
		if err != nil {
			return 1, err
		}
		d := eval.Compare(a, b)
		if *jsonOut {
			return 0, printEvalDiffJSON(os.Stdout, &d)
		}
		printEvalDiff(newRenderer(false), d)
		return 0, nil
	}
	if len(args) >= 1 && args[0] == "setup" {
		return cmdEvalSetup(args[1:])
	}
	if len(args) >= 1 && args[0] == "show" {
		if len(args) != 2 {
			return 2, errors.New("usage: hrn eval show <eval-id>")
		}
		rec, err := eval.LoadRecord(args[1])
		if err != nil {
			return 1, err
		}
		printEval(newRenderer(false), rec)
		return 0, nil
	}
	fs := flag.NewFlagSet("eval", flag.ContinueOnError)
	parallel := fs.Int("parallel", 0, "")
	keep := fs.Bool("keep", false, "")
	jsonOut := fs.Bool("json", false, "")
	var verbose bool
	for _, name := range []string{"v", "verbose"} {
		fs.BoolVar(&verbose, name, false, "")
	}
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, nil
		}
		return 2, errors.New("invalid arguments")
	}
	if fs.NArg() != 1 {
		return 2, errors.New("usage: hrn eval [flags] <eval.json>")
	}
	spec, err := eval.LoadSpec(fs.Arg(0))
	if err != nil {
		return 2, err
	}
	if _, err := cliBackendLayers(os.Stderr); err != nil {
		return 2, err
	}
	if *parallel > 0 {
		spec.Parallel = *parallel
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	r := newRenderer(false)
	if *jsonOut {
		r.out = os.Stderr
	}
	rec, res, err := eval.Run(ctx, spec, func(e batch.Event) {
		if e.Kind == "tool" && !verbose {
			return
		}
		r.Line(printable(fmt.Sprintf("[%s] %s", e.Task, e.Text)))
	})
	if err != nil && rec.ID == "" {
		return 1, err
	}
	failed := err != nil
	if failed {
		r.Line(r.c(red, "error: "+err.Error()))
	}

	// The worktrees are the evidence; they go only when the record is safe.
	if !*keep {
		if err := batch.Remove(res); err != nil {
			r.Line(r.c(red, "removing worktrees: "+err.Error()))
		}
	}

	if *jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rec)
	} else {
		printEval(r, rec)
		if *keep {
			r.Line(r.c(dim, "worktrees kept; remove them with: hrn batch rm "+rec.BatchID))
			for _, id := range rec.RerunBatchIDs {
				r.Line(r.c(dim, "and the rerun's: hrn batch rm "+id))
			}
		}
	}
	if unavailable := evalUnavailableProviders(res); unavailable != "" {
		return 1, errors.New("no eval cell started: " + unavailable)
	}
	// A failing variant is data; a failing eval is not.
	if failed {
		return 1, nil
	}
	return 0, nil
}

// Re-check availability at the end so a provider installed during the eval reads as available.
func evalUnavailableProviders(res batch.Result) string {
	if len(res.Tasks) == 0 {
		return ""
	}
	var reasons []string
	seen := map[string]bool{}
	for _, task := range res.Tasks {
		if len(task.Attempts) == 0 {
			// A cell skipped for its plan's quota never started either.
			if task.Status != batch.StatusFail || task.Error == "" {
				return ""
			}
			if !seen[task.Error] {
				seen[task.Error] = true
				reasons = append(reasons, task.Error)
			}
			continue
		}
		for _, attempt := range task.Attempts {
			if attempt.DidNotStart == "" {
				return ""
			}
			backend, err := agent.Get(attempt.Backend)
			if err != nil {
				return ""
			}
			_, err = backend.Detect()
			if err == nil || !strings.Contains(attempt.DidNotStart, err.Error()) {
				return ""
			}
			if !seen[attempt.Backend] {
				seen[attempt.Backend] = true
				reasons = append(reasons, attempt.Backend+": "+err.Error())
			}
		}
	}
	return strings.Join(reasons, "; ")
}

func printEval(r *renderer, rec eval.Record) {
	r.Line("")
	judged := rec.Spec.Judge != nil
	spread := slices.ContainsFunc(rec.Table.Variants, func(v eval.VariantRow) bool { return v.JudgeRepeats > 1 })
	flags := slices.ContainsFunc(rec.Table.Variants, func(v eval.VariantRow) bool { return v.RefusalFlags > 0 })
	head := fmt.Sprintf("  %-20s %6s %9s %12s %11s %7s %7s %9s", "variant", "pass", "attempts", "median cost", "median time", "turns", "tools", "context")
	if flags {
		head += fmt.Sprintf(" %13s", "refusal flags")
	}
	if judged {
		head += fmt.Sprintf(" %6s", "judge")
	}
	if judged && spread {
		head += fmt.Sprintf(" %9s", "spread")
	}
	r.Line(head)
	for _, v := range rec.Table.Variants {
		line := fmt.Sprintf("  %-20s %6s %9d %12s %11s %7s %7s %9s",
			v.Name, report.Share(v.PassRate()), v.Attempts,
			report.KnownMoney(v.MedianCostUSD, v.CostKnown(), v.CostEstimate),
			v.MedianDuration.Round(time.Second), report.Number(v.MedianTurns),
			report.Number(v.MedianTools), report.Number(v.MedianContext))
		if flags {
			line += fmt.Sprintf(" %13d", v.RefusalFlags)
		}
		if judged {
			score := "-"
			if v.Judged > 0 {
				score = fmt.Sprintf("%.1f", v.MeanScore)
			}
			line += fmt.Sprintf(" %6s", score)
		}
		if judged && spread {
			between := "-"
			if v.Judged > 0 && v.JudgeRepeats > 1 {
				between = fmt.Sprintf("%.1f-%.1f", v.ScoreMin, v.ScoreMax)
			}
			line += fmt.Sprintf(" %9s", between)
		}
		r.Line(line)
		var notes []string
		for _, c := range v.Criteria {
			line := fmt.Sprintf("    %s: %d/%d met", printable(c.ID), c.Met, c.Scored)
			if (v.JudgeRepeats > 1 || rec.Spec.Judge != nil && rec.Spec.Judge.Repeats > 1) && c.Disagreed > 0 {
				line += fmt.Sprintf(", %d disagreed", c.Disagreed)
			}
			r.Line(line)
		}
		notes = append(notes, fmt.Sprintf("start rate %s", report.Share(v.BackendStartRate)))
		if v.Reruns > 0 {
			notes = append(notes, fmt.Sprintf("%d reruns (%d exhausted)", v.Reruns, v.RerunsExhausted))
		}
		if len(v.Statuses) > 1 || v.Statuses["ok"] != v.Attempts {
			notes = append(notes, statuses(v.Statuses))
		}
		if v.Unchanged > 0 {
			notes = append(notes, fmt.Sprintf("%d of %d passes changed nothing", v.Unchanged, v.Passed))
		}
		if v.AgentCommitted > 0 {
			notes = append(notes, fmt.Sprintf("%d of %d cells committed on their own", v.AgentCommitted, v.Attempts))
		}
		if v.CellsWithoutCost > 0 {
			notes = append(notes, fmt.Sprintf("%d of %d cells without a cost", v.CellsWithoutCost, v.Attempts))
		}
		if v.DidNotAct > 0 {
			notes = append(notes, fmt.Sprintf("%d did not act", v.DidNotAct))
		}
		if v.DidNotStart > 0 {
			notes = append(notes, fmt.Sprintf("%d did not start", v.DidNotStart))
		}
		// Older records lack passing medians; preserve their fallback display.
		if v.Passed > 0 && v.Passed < v.Attempts-v.DidNotAct-v.DidNotStart && (v.PassedCostKnown || v.MedianContextPassed > 0) {
			notes = append(notes, fmt.Sprintf("passing cells: median cost %s, context %s",
				report.KnownMoney(v.MedianCostPassedUSD, v.PassedCostKnown, v.CostEstimate), report.Number(v.MedianContextPassed)))
		}
		if len(notes) > 0 {
			r.Line(r.c(dim, "  "+strings.Repeat(" ", 20)+strings.Join(notes, " · ")))
		}
	}

	for _, v := range rec.Table.Variants {
		printToolStats(r, fmt.Sprintf("%s (%d attempts)", v.Name, v.AttemptsWithToolStats), v.ToolStats, nil, false)
	}

	if len(rec.Table.Tasks) > 0 {
		var names []string
		for _, v := range rec.Table.Variants {
			names = append(names, v.Name)
		}
		scores := map[string]string{}
		var tasks []string
		for _, row := range rec.Table.Tasks {
			if _, seen := scores[row.Task+"/"+row.Variant]; !seen {
				scores[row.Task+"/"+row.Variant] = row.Score()
			}
			if !slices.Contains(tasks, row.Task) {
				tasks = append(tasks, row.Task)
			}
		}
		// A score with its repeats' spread is wider than the usual column.
		width := 10
		for _, s := range scores {
			width = max(width, len(s))
		}
		r.Line("")
		head := fmt.Sprintf("  %-20s", "task")
		for _, n := range names {
			head += fmt.Sprintf(" %*s", width, n)
		}
		r.Line(head)
		for _, task := range tasks {
			line := fmt.Sprintf("  %-20s", task)
			for _, n := range names {
				line += fmt.Sprintf(" %*s", width, scores[task+"/"+n])
			}
			r.Line(line)
		}
	}

	cells, _, _, _, _, _ := rec.Totals()
	idle := 0
	for _, v := range rec.Table.Variants {
		idle += v.DidNotAct
	}
	if idle == 1 {
		r.Line(r.c(dim, "1 cell did not act (no tool call, no change): re-run it; the pass rate leaves it out"))
	} else if idle > 1 {
		r.Line(r.c(dim, fmt.Sprintf("%d cells did not act (no tool call, no change): re-run them; the pass rates leave them out", idle)))
	}
	if judged {
		failed, estimate := 0, false
		for _, j := range rec.Judgements {
			if !j.Scored() {
				failed++
			}
			estimate = estimate || j.CostEstimate
		}
		note := fmt.Sprintf("judge: %d verdicts, %s", len(rec.Judgements), report.Money(rec.JudgeCostUSD, estimate))
		if rec.Spec.Judge.Repeats > 1 {
			note = fmt.Sprintf("judge: %d verdicts (%d per cell), %s", len(rec.Judgements), rec.Spec.Judge.Repeats, report.Money(rec.JudgeCostUSD, estimate))
		}
		if failed > 0 {
			note += fmt.Sprintf(", %d could not score; see --json", failed)
		}
		r.Line(r.c(dim, note))
	}
	r.Line(r.c(dim, fmt.Sprintf("── eval %s · batch %s · %d cells · %s ──",
		rec.ID, rec.BatchID, cells, rec.Duration.Round(time.Second))))
}

func statuses(h map[string]int) string {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s %d", k, h[k]))
	}
	return strings.Join(parts, ", ")
}

// approvalPrompt ends a long question with its length, as its start may have scrolled off the screen.
func approvalPrompt(req agent.ApprovalRequest) string {
	question := "allow " + req.Tool + "?"
	text, rows := tools.ApprovalText(req.Summary, len(question+"  [y/N] "))
	if !strings.HasPrefix(text, "\n") {
		return fmt.Sprintf("\n\x1b[33m%s\x1b[0m %s [y/N] ", question, text)
	}
	above := "the line above"
	if rows > 1 {
		above = fmt.Sprintf("all %d lines above", rows)
	}
	return fmt.Sprintf("\n\x1b[33m%s\x1b[0m%s\n\x1b[33mallow %s?\x1b[0m [y/N] ", question, text, above)
}
