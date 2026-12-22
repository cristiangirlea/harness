package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/runlog"
	"github.com/cristiangirlea/harness/internal/update"
)

const updateUsage = "usage: hrn update [--main | --ref REF | --file PATH] [--restart-mcp] [--dry-run] [--rollback]"

func cmdUpdate(args []string) (int, error) {
	opts, err := updateOptions(args)
	if err != nil {
		return 2, err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return update.Run(ctx, os.Stdout, opts)
}

// noteNewRelease stays quiet for scripts and agents, which would read the line or wait for the request.
func noteNewRelease(w io.Writer, terminal bool, n update.Notice) {
	if !terminal || os.Getenv("HRN_NO_UPDATE_CHECK") != "" {
		return
	}
	if line := n.Line(context.Background()); line != "" {
		fmt.Fprintln(w, line)
	}
}

func releaseNotice() update.Notice {
	return update.Notice{Home: runlog.Home(), Current: agent.Version}
}

// atTerminal is stricter than isTerminal, which also takes the null device.
func atTerminal(files ...*os.File) bool {
	for _, f := range files {
		if !isConsole(f) {
			return false
		}
	}
	return true
}

// GITHUB_TOKEN may authenticate API requests but must never reach printed output.
func updateOptions(args []string) (update.Options, error) {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	mainBranch := fs.Bool("main", false, "")
	ref := fs.String("ref", "", "")
	file := fs.String("file", "", "")
	dryRun := fs.Bool("dry-run", false, "")
	rollback := fs.Bool("rollback", false, "")
	restartMCP := fs.Bool("restart-mcp", false, "")
	fs.Usage = func() {}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return update.Options{}, errors.New(updateUsage)
		}
		return update.Options{}, fmt.Errorf("%w\n%s", err, updateUsage)
	}
	if fs.NArg() != 0 {
		return update.Options{}, fmt.Errorf("unexpected argument %q\n%s", fs.Arg(0), updateUsage)
	}
	sources := 0
	for _, set := range []bool{*mainBranch, *ref != "", *file != ""} {
		if set {
			sources++
		}
	}
	if sources > 1 {
		return update.Options{}, fmt.Errorf("--main, --ref and --file name one source each; give one\n%s", updateUsage)
	}
	if *rollback && sources > 0 {
		return update.Options{}, fmt.Errorf("--rollback puts the backups back; it takes no source\n%s", updateUsage)
	}
	opts := update.Options{DryRun: *dryRun, Rollback: *rollback, RestartMCP: *restartMCP, Home: runlog.Home()}
	switch {
	case *mainBranch:
		opts.Source.Ref = "main"
	case *ref != "":
		opts.Source.Ref = *ref
	case *file != "":
		opts.Source.File = *file
	case !*rollback:
		opts.Source.Release = &update.ReleaseSource{Token: os.Getenv("GITHUB_TOKEN")}
	}
	return opts, nil
}
