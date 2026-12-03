package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/blue-noah/git-commit-sentinel/internal/conventionalcommit"
	"github.com/blue-noah/git-commit-sentinel/internal/gitcli"
	"github.com/blue-noah/git-commit-sentinel/internal/telemetry"
)

// startFlush launches `telemetry-flush` detached from the hook; tests replace it.
var startFlush = startDetachedFlush

// recordTelemetry queues the event of this hook run and starts a detached
// flush (ADR 0005). It never fails the hook and never waits on the network:
// every error is ignored, and nothing happens while telemetry is inactive.
func recordTelemetry(findings []conventionalcommit.Finding) {
	settings, err := telemetry.LoadSettings(gitcli.ConfigSource{Scope: gitcli.ScopeEffective})
	if err != nil || !settings.Active() {
		return
	}
	dir, err := telemetry.DefaultDir()
	if err != nil {
		return
	}
	q := telemetry.Queue{Dir: dir}
	if event, ok := buildEvent(q, findings); ok {
		_, _ = q.Append(event.Line())
	}
	_ = startFlush()
}

func buildEvent(q telemetry.Queue, findings []conventionalcommit.Finding) (telemetry.Event, bool) {
	email, err := gitcli.AuthorEmail()
	if err != nil {
		return telemetry.Event{}, false
	}
	installation, err := q.InstallationID()
	if err != nil {
		return telemetry.Event{}, false
	}
	remote, _ := gitcli.OriginURL()
	gitVersion := "unknown"
	if v, err := gitcli.DetectVersion(); err == nil {
		gitVersion = fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	}
	fs := make([]telemetry.Finding, 0, len(findings))
	for _, f := range findings {
		fs = append(fs, telemetry.Finding{Rule: f.Rule, Level: string(f.Level)})
	}
	return telemetry.NewEvent(telemetry.Run{
		EventID: telemetry.NewEventID(), At: time.Now(), Email: email, InstallationID: installation,
		RemoteURL: remote, Findings: fs, ToolVersion: currentVersion(), GitVersion: gitVersion,
		OS: runtime.GOOS, Arch: runtime.GOARCH,
	}), true
}

func startDetachedFlush() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(self, "telemetry-flush")
	cmd.SysProcAttr = detachedProcAttr()
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// runTelemetryFlush delivers the queue (started by the hook, not meant to
// be run by hand). It stays silent: nobody reads its output; doctor shows
// the outcome from last-flush.json.
func runTelemetryFlush(_ []string) int {
	src := gitcli.ConfigSource{Scope: gitcli.ScopeEffective}
	settings, err := telemetry.LoadSettings(src)
	if err != nil || !settings.Active() {
		return 0
	}
	sink, err := telemetry.NewSink(settings.SinkName, src)
	if err != nil {
		return 1
	}
	dir, err := telemetry.DefaultDir()
	if err != nil {
		return 1
	}
	telemetry.UserAgentVersion = currentVersion()
	if err := telemetry.Flush(context.Background(), telemetry.Queue{Dir: dir}, sink, time.Now); err != nil {
		return 1
	}
	return 0
}
