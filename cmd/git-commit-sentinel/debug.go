package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/blue-noah/git-commit-sentinel/internal/config"
	"github.com/blue-noah/git-commit-sentinel/internal/conventionalcommit"
	"github.com/blue-noah/git-commit-sentinel/internal/gitcli"
)

// DebugEnv turns on the hook's debug lines on stderr: what it read, from
// where, and each telemetry step. They never hold the token nor the email.
const DebugEnv = "GIT_COMMIT_SENTINEL_DEBUG"

// debugSink is where debug lines go when debugging is on; tests replace it.
var debugSink io.Writer = os.Stderr

// debugOut is nil while debugging is off.
var debugOut io.Writer

func enableDebug() {
	debugOut = nil
	if v := strings.TrimSpace(os.Getenv(DebugEnv)); v != "" && v != "0" {
		debugOut = debugSink
	}
}

func debugging() bool { return debugOut != nil }

func debugf(format string, args ...any) {
	if debugOut != nil {
		fmt.Fprintf(debugOut, "git-commit-sentinel: debug: "+format+"\n", args...)
	}
}

// debugConfig shows the effective rules and every enforcement key with the
// file that sets it (telemetry keys are left out: one holds the token).
func debugConfig(cfg config.Config) {
	if !debugging() {
		return
	}
	for _, r := range conventionalcommit.Rules() {
		debugf("rule %s: %s", r.Name(), conventionalcommit.EffectiveLevel(cfg, r))
	}
	debugf("types: %s", strings.Join(cfg.AllowedTypes(), ","))
	debugf("header max length: %d", cfg.MaxHeaderLength())
	entries, err := gitcli.ConfigEntries(configKeys)
	if err != nil {
		debugf("reading config origins: %v", err)
		return
	}
	if len(entries) == 0 {
		debugf("no commitsentinel settings in git config: built-in defaults")
	}
	for _, e := range entries {
		debugf("%s = %s (%s)", e.Key, e.Value, shortPath(e.Origin))
	}
}
