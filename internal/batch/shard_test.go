package batch

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Starting git is most of this package's time and stalls on a loaded Windows machine, so a
// plain whole-package run is dealt over several copies of the test binary.
const (
	defaultShards = 4
	// shardsEnv sets how many copies run; 1 keeps the run in one process.
	shardsEnv = "HRN_TEST_SHARDS"
	// shardEnv marks a copy that runs one share, so it is not split again.
	shardEnv = "HRN_BATCH_TEST_SHARD"
	// Windows takes a command line of at most 32767 characters.
	maxRunPattern = 30000
	// go test kills a run a minute or more after its timeout.
	shardHeadroom = 30 * time.Second
)

// plainRun reports whether args hold only flags that mean the same in every shard.
func plainRun(args []string) bool {
	for _, a := range args {
		if a == "-test.paniconexit0" {
			continue
		}
		if !slices.ContainsFunc([]string{"-test.timeout=", "-test.count=", "-test.v=", "-test.short="}, func(p string) bool { return strings.HasPrefix(a, p) }) {
			return false
		}
	}
	return true
}

func shardCount(value string, cpus int) int {
	if n, err := strconv.Atoi(value); err == nil && n > 0 {
		return n
	}
	return min(defaultShards, cpus)
}

func splittable(args []string, shards string, cpus int) bool {
	return os.Getenv(shardEnv) == "" && shardCount(shards, cpus) > 1 && plainRun(args)
}

// deal gives each shard every nth test, so one file's slow tests spread over the shards.
func deal(names []string, n int) [][]string {
	shares := make([][]string, min(n, len(names)))
	for i, name := range names {
		shares[i%len(shares)] = append(shares[i%len(shares)], name)
	}
	return shares
}

func runPattern(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = regexp.QuoteMeta(name)
	}
	return "^(" + strings.Join(quoted, "|") + ")$"
}

// shardArgs gives a shard less time than the run: go test kills a late run and its held output with it.
func shardArgs(args, share []string) []string {
	out := slices.Clone(args)
	for i, a := range out {
		value, ok := strings.CutPrefix(a, "-test.timeout=")
		if d, err := time.ParseDuration(value); ok && err == nil && d > 2*shardHeadroom {
			out[i] = "-test.timeout=" + (d - shardHeadroom).String()
		}
	}
	return append(out, "-test.run="+runPattern(share))
}

func fits(shares [][]string) bool {
	return !slices.ContainsFunc(shares, func(share []string) bool { return len(runPattern(share)) > maxRunPattern })
}

// listTests keeps every line the binary lists: a stray line matches no test, a dropped one would skip a test.
func listTests(bin string) ([]string, error) {
	cmd := exec.Command(bin, "-test.list=.")
	cmd.Env = append(os.Environ(), shardEnv+"=list")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("listing the tests: %w", err)
	}
	return strings.Fields(string(out)), nil
}

// runShards runs each share in its own copy of the binary and prints a copy's output whole when it ends.
func runShards(bin string, args []string, shares [][]string, out io.Writer) int {
	var mu sync.Mutex
	var wg sync.WaitGroup
	code := 0
	for i, share := range shares {
		wg.Go(func() {
			cmd := exec.Command(bin, shardArgs(args, share)...)
			cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%d/%d", shardEnv, i+1, len(shares)))
			text, err := cmd.CombinedOutput()
			mu.Lock()
			defer mu.Unlock()
			_, _ = out.Write(text)
			if err != nil {
				fmt.Fprintf(out, "shard %d of %d failed: %v\n", i+1, len(shares), err)
				code = 1
			}
		})
	}
	wg.Wait()
	return code
}

// splitRun runs a plain whole-package run as shards and reports whether it did.
func splitRun() (int, bool) {
	shards, cpus := os.Getenv(shardsEnv), runtime.NumCPU()
	if !splittable(os.Args[1:], shards, cpus) {
		return 0, false
	}
	names, err := listTests(os.Args[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "running in one process:", err)
		return 0, false
	}
	shares := deal(names, shardCount(shards, cpus))
	if len(shares) < 2 || !fits(shares) {
		return 0, false
	}
	return runShards(os.Args[0], os.Args[1:], shares, os.Stdout), true
}

func TestOnlyAPlainWholePackageRunIsSplit(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
		want bool
	}{
		{"the check's run", []string{"-test.paniconexit0", "-test.count=1", "-test.timeout=40m0s"}, true},
		{"a json run", []string{"-test.paniconexit0", "-test.v=test2json", "-test.timeout=10m0s", "-test.count=3"}, true},
		{"a short run", []string{"-test.paniconexit0", "-test.timeout=10m0s", "-test.short=true"}, true},
		{"the binary by itself", nil, true},
		{"chosen tests", []string{"-test.paniconexit0", "-test.timeout=10m0s", "-test.run=TestMerge"}, false},
		{"skipped tests", []string{"-test.paniconexit0", "-test.skip=TestMerge"}, false},
		{"a cached run, which needs its one log file", []string{"-test.testlogfile=testlog.txt", "-test.paniconexit0", "-test.timeout=10m0s"}, false},
		{"a coverage run", []string{"-test.paniconexit0", "-test.gocoverdir=cover", "-test.timeout=10m0s"}, false},
		{"a listing", []string{"-test.list=."}, false},
		{"a benchmark run", []string{"-test.paniconexit0", "-test.bench=."}, false},
		{"a fail-fast run", []string{"-test.paniconexit0", "-test.failfast=true"}, false},
		{"a flag in two words", []string{"-test.timeout", "40m"}, false},
		{"a longer flag that starts like an allowed one", []string{"-test.vet=off"}, false},
	} {
		if got := plainRun(c.args); got != c.want {
			t.Errorf("%s: plainRun(%q) = %v, want %v", c.name, c.args, got, c.want)
		}
	}
}

func TestTheShardCountComesFromTheEnvironmentOrTheDefault(t *testing.T) {
	for _, c := range []struct {
		value string
		cpus  int
		want  int
	}{
		{"", 32, defaultShards},
		{"", 2, 2},
		{"", 1, 1},
		{"1", 32, 1},
		{"6", 2, 6},
		{"0", 32, defaultShards},
		{"-3", 32, defaultShards},
		{"many", 32, defaultShards},
	} {
		if got := shardCount(c.value, c.cpus); got != c.want {
			t.Errorf("shardCount(%q, %d) = %d, want %d", c.value, c.cpus, got, c.want)
		}
	}
}

func TestDealingGivesEveryTestToExactlyOneShard(t *testing.T) {
	var names []string
	for i := range 11 {
		names = append(names, "Test"+string(rune('A'+i)))
	}
	for n := 1; n <= 12; n++ {
		shares := deal(names, n)
		if len(shares) != min(n, len(names)) {
			t.Fatalf("deal over %d: %d shares, want one per shard and none empty", n, len(shares))
		}
		var all []string
		for _, s := range shares {
			if len(s) == 0 || len(s) > (len(names)+n-1)/n {
				t.Errorf("deal over %d: a share of %d tests, want between 1 and %d", n, len(s), (len(names)+n-1)/n)
			}
			all = append(all, s...)
		}
		slices.Sort(all)
		if !slices.Equal(all, names) {
			t.Errorf("deal over %d: the shares hold %v, want each of %v once", n, all, names)
		}
	}
	if shares := deal(nil, 4); len(shares) != 0 {
		t.Errorf("no tests dealt into %d shares, want none", len(shares))
	}
	if got := deal(names, 4)[1]; !slices.Equal(got, []string{"TestB", "TestF", "TestJ"}) {
		t.Errorf("the second of four shares = %v, want every fourth test so one file's tests spread out", got)
	}
}

func TestARunPatternMatchesItsTestsAndNoOthers(t *testing.T) {
	got := runPattern([]string{"TestMerge", "TestRun.Odd"})
	if want := `^(TestMerge|TestRun\.Odd)$`; got != want {
		t.Fatalf("runPattern = %q, want %q", got, want)
	}
}

func TestAShardTimesOutBeforeTheRunThatHoldsItsOutput(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"-test.timeout=40m0s", "-test.timeout=39m30s"},
		{"-test.timeout=10m0s", "-test.timeout=9m30s"},
		{"-test.timeout=45s", "-test.timeout=45s"},
		{"-test.timeout=0", "-test.timeout=0"},
		{"-test.timeout=soon", "-test.timeout=soon"},
	} {
		args := []string{"-test.paniconexit0", c.in, "-test.count=1"}
		got := shardArgs(args, []string{"TestOne", "TestTwo"})
		want := []string{"-test.paniconexit0", c.want, "-test.count=1", "-test.run=^(TestOne|TestTwo)$"}
		if !slices.Equal(got, want) {
			t.Errorf("shardArgs(%q) = %q, want %q", args, got, want)
		}
		if args[1] != c.in {
			t.Errorf("shardArgs changed the run's own arguments to %q", args)
		}
	}
}

func TestSharesWhoseNamesDoNotFitACommandLineAreNotRun(t *testing.T) {
	long := strings.Repeat("TestWithAVeryLongName", maxRunPattern/len("TestWithAVeryLongName"))
	if fits([][]string{{"TestShort"}, {long, "TestOneMore"}}) {
		t.Error("a share longer than a command line fits")
	}
	if !fits([][]string{{"TestShort"}, {"TestOneMore"}}) {
		t.Error("two short shares do not fit")
	}
}

func TestListingNamesTheBinarysTests(t *testing.T) {
	names, err := listTests(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"TestListingNamesTheBinarysTests", "TestHelperShardFails", "TestRunPassesGateAndCommits"} {
		if !slices.Contains(names, want) {
			t.Errorf("the listing lacks %s", want)
		}
	}
	for _, name := range names {
		if strings.TrimSpace(name) != name || name == "" || strings.ContainsAny(name, " \t") {
			t.Errorf("the listing holds %q, which is no test name", name)
		}
	}
}

func TestABinaryThatCannotListItsTestsIsAnError(t *testing.T) {
	names, err := listTests(filepath.Join(t.TempDir(), "no-such-binary"))
	if err == nil || len(names) != 0 {
		t.Fatalf("listTests = %q, %v; want an error and no names", names, err)
	}
}

// The shard helpers stand in for a package's tests; two misbehave only when asked to.
func TestHelperShardPasses(t *testing.T) {}

func TestHelperShardAlsoPasses(t *testing.T) {}

func TestHelperShardFails(t *testing.T) {
	if os.Getenv("HRN_TEST_SHARD_FAIL") != "" {
		t.Fatal("asked to fail")
	}
}

func TestHelperShardHangs(t *testing.T) {
	if os.Getenv("HRN_TEST_SHARD_HANG") != "" {
		time.Sleep(time.Hour)
	}
}

func TestAShardThatTimesOutFailsTheRunAndKeepsItsOutput(t *testing.T) {
	t.Setenv("HRN_TEST_SHARD_HANG", "1")
	// The timeout kills the shard before it removes its temporary home, so that goes where this test cleans up.
	tmp := t.TempDir()
	for _, k := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(k, tmp)
	}
	var out bytes.Buffer
	code := runShards(os.Args[0], []string{"-test.timeout=1s", "-test.v=true"}, [][]string{{"TestHelperShardPasses", "TestHelperShardHangs"}}, &out)
	if code == 0 {
		t.Fatalf("exit code 0 though a test timed out:\n%s", out.String())
	}
	if homes, _ := filepath.Glob(filepath.Join(tmp, "hrn-test-home-*")); len(homes) != 1 {
		t.Errorf("the shard's temporary home is not under this test's folder: %q", homes)
	}
	for _, want := range []string{"--- PASS: TestHelperShardPasses ", "panic: test timed out after 1s", "TestHelperShardHangs", "shard 1 of 1 failed"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the output lacks %q:\n%s", want, out.String())
		}
	}
}

func TestASplitRunRunsEachShareInItsOwnProcessAndFailsWhenOneFails(t *testing.T) {
	shares := [][]string{{"TestHelperShardPasses", "TestHelperShardFails"}, {"TestHelperShardAlsoPasses"}}
	args := []string{"-test.count=1", "-test.v=true"}

	var out bytes.Buffer
	if code := runShards(os.Args[0], args, shares, &out); code != 0 {
		t.Fatalf("exit code %d, want 0:\n%s", code, out.String())
	}
	for _, name := range slices.Concat(shares...) {
		if n := strings.Count(out.String(), "--- PASS: "+name+" "); n != 1 {
			t.Errorf("%s passed %d times, want once:\n%s", name, n, out.String())
		}
	}
	if n := strings.Count(out.String(), "=== RUN"); n != 3 {
		t.Errorf("%d tests ran, want only the 3 named:\n%s", n, out.String())
	}

	t.Setenv("HRN_TEST_SHARD_FAIL", "1")
	out.Reset()
	if code := runShards(os.Args[0], args, shares, &out); code == 0 {
		t.Fatalf("exit code 0 though a test failed:\n%s", out.String())
	}
	for _, want := range []string{"--- FAIL: TestHelperShardFails ", "--- PASS: TestHelperShardPasses ", "--- PASS: TestHelperShardAlsoPasses ", "shard 1 of 2 failed"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the output lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "shard 2 of 2 failed") {
		t.Errorf("the passing shard is reported as failed:\n%s", out.String())
	}
}

func TestAShardThatCannotStartFailsTheRun(t *testing.T) {
	var out bytes.Buffer
	code := runShards(filepath.Join(t.TempDir(), "no-such-binary"), nil, [][]string{{"TestHelperShardPasses"}}, &out)
	if code == 0 || !strings.Contains(out.String(), "shard 1 of 1 failed") {
		t.Fatalf("exit code %d, output %q; want a failure that names the shard", code, out.String())
	}
}

func TestAShardIsNotSplitAgain(t *testing.T) {
	t.Setenv(shardEnv, "1/4")
	if splittable([]string{"-test.count=1"}, "", 32) {
		t.Error("a shard of a split run would split itself again")
	}
	t.Setenv(shardEnv, "")
	if !splittable([]string{"-test.count=1"}, "", 32) {
		t.Error("a plain run on 32 CPUs is not split")
	}
	if splittable([]string{"-test.count=1"}, "1", 32) {
		t.Error("a run asked for one shard is split")
	}
	if splittable([]string{"-test.run=TestMerge"}, "", 32) {
		t.Error("a run of chosen tests is split")
	}
}
