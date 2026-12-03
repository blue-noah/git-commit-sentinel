package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blue-noah/git-commit-sentinel/internal/hookfile"
)

func TestCheckHookFileManaged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "commit-msg")
	if err := os.WriteFile(path, []byte(hookfile.Render(hookBinaryPath())), 0o755); err != nil {
		t.Fatal(err)
	}
	r := checkHookFile(path)
	if r.Level != levelOK {
		t.Errorf("checkHookFile(managed) = %+v, want level OK", r)
	}
}

func TestCheckHookFileForeign(t *testing.T) {
	path := filepath.Join(t.TempDir(), "commit-msg")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho hi\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := checkHookFile(path)
	if r.Level != levelWarn {
		t.Errorf("checkHookFile(foreign) = %+v, want level WARN", r)
	}
}

func TestCheckHookFileWrittenByAnotherBinary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "commit-msg")
	if err := os.WriteFile(path, []byte(hookfile.Render("/elsewhere/git-commit-sentinel")), 0o755); err != nil {
		t.Fatal(err)
	}
	r := checkHookFile(path)
	if r.Level != levelWarn {
		t.Errorf("checkHookFile(hook for another binary) = %+v, want level WARN", r)
	}
}

func TestCheckHookFileMissing(t *testing.T) {
	r := checkHookFile(filepath.Join(t.TempDir(), "does-not-exist"))
	if r.Level != levelFail {
		t.Errorf("checkHookFile(missing) = %+v, want level FAIL", r)
	}
}

func TestCheckHookFileNotExecutable(t *testing.T) {
	original := goos
	goos = "linux"
	defer func() { goos = original }()

	path := filepath.Join(t.TempDir(), "commit-msg")
	if err := os.WriteFile(path, []byte(hookfile.Render(hookBinaryPath())), 0o644); err != nil {
		t.Fatal(err)
	}
	r := checkHookFile(path)
	if r.Level != levelFail {
		t.Errorf("checkHookFile(not executable) = %+v, want level FAIL", r)
	}
}

func TestCheckHookFileNotExecutableOnWindows(t *testing.T) {
	original := goos
	goos = "windows"
	defer func() { goos = original }()

	path := filepath.Join(t.TempDir(), "commit-msg")
	if err := os.WriteFile(path, []byte(hookfile.Render(hookBinaryPath())), 0o644); err != nil {
		t.Fatal(err)
	}
	r := checkHookFile(path)
	if r.Level != levelOK {
		t.Errorf("checkHookFile(no executable bit, windows) = %+v, want level OK", r)
	}
}

func TestCheckBinaryOnPathMissing(t *testing.T) {
	original := lookPath
	lookPath = func(string) (string, error) { return "", errors.New("not found") }
	defer func() { lookPath = original }()

	results := checkBinaryOnPath()
	if len(results) != 1 || results[0].Level != levelWarn {
		t.Errorf("checkBinaryOnPath() = %+v, want a single WARN", results)
	}
}

func TestCheckBinaryOnPathFound(t *testing.T) {
	original := lookPath
	lookPath = func(string) (string, error) { return "/usr/local/bin/git-commit-sentinel", nil }
	defer func() { lookPath = original }()

	results := checkBinaryOnPath()
	if len(results) != 1 || results[0].Level != levelOK {
		t.Errorf("checkBinaryOnPath() = %+v, want a single OK", results)
	}
}

func TestPrintReportHealthy(t *testing.T) {
	var buf bytes.Buffer
	healthy := printReport(&buf, []section{
		{"a", []checkResult{ok("fine")}},
		{"b", []checkResult{warn("meh")}},
	})
	if !healthy {
		t.Error("printReport() healthy = false, want true (no FAIL results)")
	}
	if !strings.Contains(buf.String(), "[WARN] meh") {
		t.Errorf("printReport() output = %q, want it to contain the warning", buf.String())
	}
}

func TestPrintReportUnhealthy(t *testing.T) {
	var buf bytes.Buffer
	healthy := printReport(&buf, []section{
		{"a", []checkResult{fail("broken")}},
	})
	if healthy {
		t.Error("printReport() healthy = true, want false (a FAIL result is present)")
	}
}

// --- configuration compared with the built-in defaults ---

func TestCheckConfigShowsDefaultsAsOK(t *testing.T) {
	sandboxHome(t)
	tempRepo(t)

	for _, r := range checkConfig() {
		if r.Level != levelOK {
			t.Errorf("pristine configuration: %s %s, want only [OK]", r.Level.label(), r.Message)
		}
	}
}

func TestCheckConfigMarksDifferencesAndWhereTheyAreSet(t *testing.T) {
	home := sandboxHome(t)
	tempRepo(t)
	gitConfig(t, "--global", "commitsentinel.rules.header-length", "off")
	gitConfig(t, "--global", "commitsentinel.rules.type", "error")
	gitConfig(t, "--global", "commitsentinel.headerMaxLength", "72")
	gitConfig(t, "--local", "commitsentinel.headerMaxLength", "80")
	gitConfig(t, "--local", "commitsentinel.types", "feat,fix,wip")
	gitConfig(t, "--global", "commitsentinel.rules.header-lenght", "warn")

	results := checkConfig()
	find := func(prefix string) checkResult {
		t.Helper()
		for _, r := range results {
			if strings.HasPrefix(r.Message, prefix) {
				return r
			}
		}
		t.Fatalf("no result starting with %q in %v", prefix, results)
		return checkResult{}
	}
	want := []struct {
		prefix string
		level  checkLevel
		parts  []string
	}{
		{"header-length ", levelDiff, []string{" off ", "default warn", "set in ~/.gitconfig"}},
		{"type ", levelOK, []string{" error ", "set in ~/.gitconfig"}},
		{"format ", levelOK, []string{" error ", "(the header matches"}},
		{"types ", levelDiff, []string{"[feat fix wip]", "added wip; removed docs,", "set in .git/config"}},
		{"headerMaxLength ", levelDiff, []string{" 80 ", "default 100", "set in .git/config, overriding ~/.gitconfig"}},
		{"commitsentinel.rules.header-lenght ", levelWarn, []string{"in ~/.gitconfig: no such rule, ignored", "header-length"}},
	}
	for _, w := range want {
		r := find(w.prefix)
		if r.Level != w.level {
			t.Errorf("%s: level %s, want %s", r.Message, r.Level.label(), w.level.label())
		}
		for _, part := range w.parts {
			if !strings.Contains(r.Message, part) {
				t.Errorf("%q does not contain %q", r.Message, part)
			}
		}
	}
	for _, r := range results {
		if strings.Contains(r.Message, home) {
			t.Errorf("%q: home directory not shortened to ~", r.Message)
		}
	}
}

func TestCheckConfigIgnoresTelemetryKeys(t *testing.T) {
	sandboxHome(t)
	tempRepo(t)
	gitConfig(t, "--global", "commitsentinel.telemetry.http.token", "secret-token")

	for _, r := range checkConfig() {
		if r.Level != levelOK || strings.Contains(r.Message, "secret-token") {
			t.Errorf("%s %s: telemetry keys are not enforcement settings", r.Level.label(), r.Message)
		}
	}
}

func TestDoctorStaysHealthyWithDifferences(t *testing.T) {
	sandboxHome(t)
	fakeBinaryOnPath(t)
	tempRepo(t)
	gitConfig(t, "--local", "commitsentinel.rules.header-length", "off")

	if code := runDoctor(nil); code != 0 {
		t.Errorf("runDoctor() with a non-default rule level = %d, want 0 ([DIFF] is not a failure)", code)
	}
}

func TestTypesChange(t *testing.T) {
	defaults := []string{"feat", "fix", "docs"}
	cases := []struct {
		types []string
		want  string
	}{
		{[]string{"feat", "fix", "docs", "wip"}, "vs default: added wip"},
		{[]string{"feat"}, "vs default: removed fix, docs"},
		{[]string{"feat", "wip"}, "vs default: added wip; removed fix, docs"},
		{[]string{"docs", "fix", "feat"}, "default types, in another order"},
	}
	for _, c := range cases {
		if got := typesChange(defaults, c.types); got != c.want {
			t.Errorf("typesChange(%v) = %q, want %q", c.types, got, c.want)
		}
	}
}

func TestDescribeOrigins(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	global := filepath.Join(home, ".gitconfig")
	cases := []struct {
		origins []string
		want    string
	}{
		{nil, ""},
		{[]string{global}, "~/.gitconfig"},
		{[]string{filepath.Join(home, ".config", "git", "config")}, "~/.config/git/config"},
		{[]string{"/etc/gitconfig", global, ".git/config"}, ".git/config, overriding /etc/gitconfig, ~/.gitconfig"},
		{[]string{".git/config", ".git/config"}, ".git/config"},
		{[]string{"/elsewhere/config"}, "/elsewhere/config"},
	}
	for _, c := range cases {
		if got := describeOrigins(c.origins); got != c.want {
			t.Errorf("describeOrigins(%v) = %q, want %q", c.origins, got, c.want)
		}
	}
}

func TestShortPathOutsideHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	outside := filepath.Join(filepath.Dir(home), "other", "config")
	if got := shortPath(outside); got != outside {
		t.Errorf("shortPath(%q) = %q, want it unchanged", outside, got)
	}
	t.Setenv("HOME", "")
	if got := shortPath(".git/config"); got != ".git/config" {
		t.Errorf("shortPath(relative) = %q, want it unchanged", got)
	}
}

func TestSettingResultWithoutOrigin(t *testing.T) {
	// A non-default value with no origin happens only if git and Load disagree;
	// it is still reported, without a file.
	if r := settingResult("x", "about", false, "default y", ""); r.Level != levelDiff || r.Message != "x (default y)" {
		t.Errorf("settingResult = %s %q", r.Level.label(), r.Message)
	}
}
