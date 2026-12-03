package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/blue-noah/git-commit-sentinel/internal/config"
	"github.com/blue-noah/git-commit-sentinel/internal/conventionalcommit"
	"github.com/blue-noah/git-commit-sentinel/internal/gitcli"
	"github.com/blue-noah/git-commit-sentinel/internal/hookfile"
	"github.com/blue-noah/git-commit-sentinel/internal/telemetry"
)

var lookPath = exec.LookPath

var goos = runtime.GOOS

type checkLevel int

const (
	levelOK checkLevel = iota
	levelWarn
	levelFail
	// levelDiff marks a setting that differs from the built-in default: a
	// deliberate choice, not a problem, but worth seeing.
	levelDiff
)

func (l checkLevel) label() string {
	switch l {
	case levelOK:
		return "[OK]  "
	case levelWarn:
		return "[WARN]"
	case levelDiff:
		return "[DIFF]"
	default:
		return "[FAIL]"
	}
}

type checkResult struct {
	Level   checkLevel
	Message string
}

func ok(format string, a ...any) checkResult { return checkResult{levelOK, fmt.Sprintf(format, a...)} }
func warn(format string, a ...any) checkResult {
	return checkResult{levelWarn, fmt.Sprintf(format, a...)}
}
func fail(format string, a ...any) checkResult {
	return checkResult{levelFail, fmt.Sprintf(format, a...)}
}
func diff(format string, a ...any) checkResult {
	return checkResult{levelDiff, fmt.Sprintf(format, a...)}
}

type section struct {
	Title   string
	Results []checkResult
}

func runDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprintln(os.Stderr, "usage: git-commit-sentinel doctor") }
	if err := fs.Parse(args); err != nil {
		return 2
	}

	sections := []section{
		{"git", checkGit()},
		{"binary", checkBinaryOnPath()},
		{"global hook", checkGlobalHook()},
		{"local repository", checkLocalRepoSection()},
		{"effective configuration", checkConfig()},
		{"telemetry", checkTelemetry()},
	}

	healthy := printReport(os.Stdout, sections)

	fmt.Println()
	if !healthy {
		fmt.Println("some checks failed — see [FAIL] lines above.")
		return 1
	}
	fmt.Println("all checks passed.")
	return 0
}

func printReport(w io.Writer, sections []section) (healthy bool) {
	healthy = true
	for _, s := range sections {
		fmt.Fprintln(w, s.Title)
		for _, r := range s.Results {
			fmt.Fprintf(w, "%s %s\n", r.Level.label(), r.Message)
			if r.Level == levelFail {
				healthy = false
			}
		}
		fmt.Fprintln(w)
	}
	return healthy
}

func checkGit() []checkResult {
	ver, err := gitcli.DetectVersion()
	if err != nil {
		return []checkResult{fail("%v", err)}
	}
	results := []checkResult{ok("version %s", ver)}
	if ver.AtLeast(2, 9) {
		results = append(results, ok("supports core.hooksPath (global installs available)"))
	} else {
		results = append(results, warn("git < 2.9.0: global installs via core.hooksPath are not supported; use `setup -scope local` in each repository"))
	}
	return results
}

func checkBinaryOnPath() []checkResult {
	p, err := lookPath(hookfile.BinaryName)
	if err != nil {
		return []checkResult{warn(
			"%q not found on PATH: hooks written by `setup` run it by full path, but you can't run it by name",
			hookfile.BinaryName,
		)}
	}
	return []checkResult{ok("found at %s", p)}
}

func checkGlobalHook() []checkResult {
	hooksPath, isSet, err := gitcli.ConfigGet(gitcli.ScopeGlobal, "core.hooksPath")
	if err != nil {
		return []checkResult{fail("%v", err)}
	}
	if !isSet {
		return []checkResult{warn("core.hooksPath is not set globally; run `git-commit-sentinel setup` to install it")}
	}
	return []checkResult{
		ok("core.hooksPath = %s", hooksPath),
		checkHookFile(filepath.Join(hooksPath, "commit-msg")),
	}
}

func checkLocalRepoSection() []checkResult {
	if !gitcli.InsideRepo() {
		return []checkResult{ok("not inside one, skipping")}
	}
	return checkLocalRepo()
}

func checkLocalRepo() []checkResult {
	root, err := gitcli.RepoRoot()
	if err != nil {
		return []checkResult{fail("%v", err)}
	}
	results := []checkResult{ok("repository: %s", root)}

	localOverride, hasLocalOverride, err := gitcli.ConfigGet(gitcli.ScopeLocal, "core.hooksPath")
	if err != nil {
		return append(results, fail("%v", err))
	}
	if hasLocalOverride {
		resolved := localOverride
		if !filepath.IsAbs(resolved) {
			resolved = filepath.Join(root, resolved)
		}
		return append(results,
			ok("local core.hooksPath = %s (overrides global)", localOverride),
			checkHookFile(filepath.Join(resolved, "commit-msg")),
		)
	}

	_, hasGlobal, err := gitcli.ConfigGet(gitcli.ScopeGlobal, "core.hooksPath")
	if err != nil {
		return append(results, fail("%v", err))
	}
	gitDir, err := gitcli.GitDir()
	if err != nil {
		return append(results, fail("%v", err))
	}

	localHook := filepath.Join(gitDir, "hooks", "commit-msg")
	switch _, statErr := os.Stat(localHook); {
	case statErr == nil:
		results = append(results, checkHookFile(localHook))
		if hasGlobal {
			results = append(results, warn(".git/hooks/commit-msg is ignored because global core.hooksPath is set; git only consults one hooksPath"))
		}
	case hasGlobal:
		results = append(results, ok("no local hook; relying on the global install"))
	default:
		results = append(results, warn("no local or global hook installed; commits in this repository are not validated"))
	}
	return results
}

// configKeys matches the enforcement keys in git config; telemetry keys
// (which may hold a token) are left out.
const configKeys = `^commitsentinel\.(types|headermaxlength|rules\..+)$`

// checkConfig shows the effective value of every setting. Those that
// differ from the built-in default are marked [DIFF], with the default and
// the file that sets them.
func checkConfig() []checkResult {
	cfg, err := config.Load(gitcli.ConfigSource{Scope: gitcli.ScopeEffective}, conventionalcommit.RuleNames())
	if err != nil {
		return []checkResult{fail("%v", err)}
	}
	entries, err := gitcli.ConfigEntries(configKeys)
	if err != nil {
		return []checkResult{fail("%v", err)}
	}
	origins := map[string][]string{}
	for _, e := range entries {
		key := strings.ToLower(e.Key)
		origins[key] = append(origins[key], e.Origin)
	}
	where := func(key string) string { return describeOrigins(origins[strings.ToLower(key)]) }

	rules := conventionalcommit.Rules()
	results := make([]checkResult, 0, len(rules)+3)
	for _, r := range rules {
		level := conventionalcommit.EffectiveLevel(cfg, r)
		results = append(results, settingResult(
			fmt.Sprintf("%-20s %-6s", r.Name(), level), r.Description(),
			level == r.DefaultLevel(), "default "+string(r.DefaultLevel()), where(config.KeyRule(r.Name())),
		))
	}

	defaults := config.Config{}
	types, defaultTypes := cfg.AllowedTypes(), defaults.AllowedTypes()
	results = append(results, settingResult(
		fmt.Sprintf("%-20s %v", "types", types), "allowed commit types",
		slices.Equal(types, defaultTypes), typesChange(defaultTypes, types), where(config.KeyTypes),
	))
	maxLen, defaultMaxLen := cfg.MaxHeaderLength(), defaults.MaxHeaderLength()
	results = append(results, settingResult(
		fmt.Sprintf("%-20s %-6d", "headerMaxLength", maxLen), "header length limit",
		maxLen == defaultMaxLen, fmt.Sprintf("default %d", defaultMaxLen), where(config.KeyHeaderMaxLength),
	))

	known := conventionalcommit.RuleNames()
	for _, e := range entries {
		rule, isRule := strings.CutPrefix(e.Key, config.KeyRule(""))
		if isRule && !slices.Contains(known, rule) {
			results = append(results, warn("%s in %s: no such rule, ignored (rules: %s)",
				e.Key, shortPath(e.Origin), strings.Join(known, ", ")))
		}
	}
	return results
}

// settingResult reports one setting: [OK] with its description when it has
// the default value, [DIFF] with how it differs and where it is set
// otherwise. A default value set explicitly still says where.
func settingResult(head, about string, isDefault bool, change, origin string) checkResult {
	if isDefault {
		if origin != "" {
			return ok("%s (%s; set in %s)", head, about, origin)
		}
		return ok("%s (%s)", head, about)
	}
	if origin == "" {
		return diff("%s (%s)", head, change)
	}
	return diff("%s (%s; set in %s)", head, change, origin)
}

// typesChange says how the allowed types differ from the default ones.
func typesChange(defaults, types []string) string {
	var added, removed []string
	for _, t := range types {
		if !slices.Contains(defaults, t) {
			added = append(added, t)
		}
	}
	for _, t := range defaults {
		if !slices.Contains(types, t) {
			removed = append(removed, t)
		}
	}
	var parts []string
	if len(added) > 0 {
		parts = append(parts, "added "+strings.Join(added, ", "))
	}
	if len(removed) > 0 {
		parts = append(parts, "removed "+strings.Join(removed, ", "))
	}
	if len(parts) == 0 {
		return "default types, in another order"
	}
	return "vs default: " + strings.Join(parts, "; ")
}

// describeOrigins names the file whose value wins (git reads them in
// order, the last one counts) and the ones it overrides.
func describeOrigins(origins []string) string {
	if len(origins) == 0 {
		return ""
	}
	last := len(origins) - 1
	s := shortPath(origins[last])
	if last > 0 {
		shadowed := make([]string, 0, last)
		for _, o := range origins[:last] {
			if o != origins[last] && !slices.Contains(shadowed, shortPath(o)) {
				shadowed = append(shadowed, shortPath(o))
			}
		}
		if len(shadowed) > 0 {
			s += ", overriding " + strings.Join(shadowed, ", ")
		}
	}
	return s
}

// shortPath writes a path under the home directory as ~/... It takes the
// home directory from HOME first, as git does, also on Windows.
func shortPath(path string) string {
	home := os.Getenv("HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home == "" || !filepath.IsAbs(path) {
		return path
	}
	rel, err := filepath.Rel(home, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path
	}
	return "~/" + filepath.ToSlash(rel)
}

func checkHookFile(path string) checkResult {
	data, err := os.ReadFile(path)
	if err != nil {
		return fail("%s: %v", path, err)
	}
	if !hookfile.IsManaged(string(data)) {
		return warn("%s exists but was not created by git-commit-sentinel", path)
	}
	// Windows has no executable bit; git for Windows runs the hook through sh.
	if goos != "windows" {
		if info, err := os.Stat(path); err == nil && info.Mode()&0o111 == 0 {
			return fail("%s is not executable", path)
		}
	}
	if string(data) != hookfile.Render(hookBinaryPath()) {
		return warn("%s was written by another git-commit-sentinel binary or version; re-run `git-commit-sentinel setup` to point it at this one", path)
	}
	return ok("%s is installed and managed", path)
}

// checkTelemetry reports whether hook runs are recorded, where they go, the
// queue, and the last delivery attempt with its trace id (ADR 0006).
func checkTelemetry() []checkResult {
	src := gitcli.ConfigSource{Scope: gitcli.ScopeEffective}
	settings, err := telemetry.LoadSettings(src)
	switch {
	case err != nil:
		return []checkResult{fail("%v", err)}
	case settings.Off:
		return []checkResult{ok("disabled (%s = off)", telemetry.KeyTelemetry)}
	case settings.SinkName == "":
		return []checkResult{ok("inactive: %s is not set", telemetry.KeySink)}
	}
	sink, err := telemetry.NewSink(settings.SinkName, src)
	if err != nil {
		return []checkResult{fail("%v", err)}
	}
	results := []checkResult{ok("sink %s", describeSink(sink))}
	dir, err := telemetry.DefaultDir()
	if err != nil {
		return append(results, fail("%v", err))
	}
	q := telemetry.Queue{Dir: dir}
	events, size, err := q.Stats()
	switch {
	case err != nil:
		results = append(results, fail("queue %s: %v", dir, err))
	case size >= telemetry.MaxQueueBytes:
		results = append(results, warn("queue full (%d events, %d KiB): new events are dropped until a delivery succeeds", events, size>>10))
	default:
		results = append(results, ok("%d events queued in %s", events, dir))
	}
	last, found, err := q.ReadLastFlush()
	switch {
	case err != nil:
		results = append(results, warn("last delivery unreadable: %v", err))
	case !found:
		results = append(results, ok("no delivery attempted yet"))
	case last.OK:
		results = append(results, ok("last delivery %s: %d events, %s, trace_id %s", last.At.Local().Format(time.DateTime), last.Events, last.Outcome, last.TraceID))
	default:
		results = append(results, warn("last delivery %s failed: %s (%s), trace_id %s; events stay queued for the next commit",
			last.At.Local().Format(time.DateTime), last.Outcome, last.Error, last.TraceID))
	}
	return results
}

func describeSink(sink telemetry.Sink) string {
	switch s := sink.(type) {
	case interface{ Endpoint() string }:
		return sink.Name() + " -> " + s.Endpoint()
	case interface{ Program() string }:
		return sink.Name() + " -> " + s.Program()
	default:
		return sink.Name()
	}
}
