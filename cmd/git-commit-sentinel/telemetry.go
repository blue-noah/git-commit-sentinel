package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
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
// With GIT_COMMIT_SENTINEL_DEBUG each step is shown, and the flush runs in
// the foreground so that its outcome can be shown too.
func recordTelemetry(findings []conventionalcommit.Finding) {
	src := gitcli.ConfigSource{Scope: gitcli.ScopeEffective}
	settings, err := telemetry.LoadSettings(src)
	switch {
	case err != nil:
		debugf("telemetry: reading settings: %v", err)
		return
	case settings.Off:
		debugf("telemetry: off (%s = off)", telemetry.KeyTelemetry)
		return
	case !settings.Active():
		debugf("telemetry: inactive, %s is not set", telemetry.KeySink)
		return
	}
	debugf("telemetry: sink %s", settings.SinkName)
	debugToken(src, settings.SinkName)
	dir, err := telemetry.DefaultDir()
	if err != nil {
		debugf("telemetry: %v", err)
		return
	}
	q := telemetry.Queue{Dir: dir}
	event, err := buildEvent(q, findings)
	if err != nil {
		debugf("telemetry: event not recorded: %v", err)
	} else {
		queued, err := q.Append(event.Line())
		switch {
		case err != nil:
			debugf("telemetry: event not queued: %v", err)
		case !queued:
			debugf("telemetry: queue full (%d bytes), event dropped", telemetry.MaxQueueBytes)
		default:
			debugf("telemetry: event %s queued in %s", event.EventID, shortPath(dir))
		}
	}
	if debugging() {
		debugFlush(src, settings, q)
		return
	}
	_ = startFlush()
}

// debugToken says whether the http token is set, never its value. The hook
// reads it from git config only, not from the environment variable setup uses.
func debugToken(src gitcli.ConfigSource, sink string) {
	if !debugging() || sink != "http" {
		return
	}
	if token, ok, _ := src.Get(telemetry.KeyHTTPToken); ok && strings.TrimSpace(token) != "" {
		debugf("telemetry: %s is set", telemetry.KeyHTTPToken)
		return
	}
	hint := ""
	if os.Getenv(TelemetryTokenEnv) != "" {
		hint = fmt.Sprintf(" (%s is read only by setup, which copies it there)", TelemetryTokenEnv)
	}
	debugf("telemetry: %s is not set%s", telemetry.KeyHTTPToken, hint)
}

// debugFlush delivers the queue in the foreground and shows the outcome.
func debugFlush(src gitcli.ConfigSource, settings telemetry.Settings, q telemetry.Queue) {
	debugf("telemetry: flushing in the foreground (debug)")
	if err := flush(src, settings, q); err != nil {
		debugf("telemetry: flush failed: %v", err)
	}
	if last, ok, err := q.ReadLastFlush(); err == nil && ok {
		debugf("telemetry: last flush: %d events, %s, ok %t, trace_id %s", last.Events, last.Outcome, last.OK, last.TraceID)
	}
	if n, _, err := q.Stats(); err == nil {
		debugf("telemetry: %d events left in the queue", n)
	}
}

func buildEvent(q telemetry.Queue, findings []conventionalcommit.Finding) (telemetry.Event, error) {
	email, err := gitcli.AuthorEmail()
	if err != nil {
		return telemetry.Event{}, fmt.Errorf("no author email: %w", err)
	}
	installation, err := q.InstallationID()
	if err != nil {
		return telemetry.Event{}, fmt.Errorf("installation id: %w", err)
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
	}), nil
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
	dir, err := telemetry.DefaultDir()
	if err != nil {
		return 1
	}
	if err := flush(src, settings, telemetry.Queue{Dir: dir}); err != nil {
		return 1
	}
	return 0
}

func flush(src gitcli.ConfigSource, settings telemetry.Settings, q telemetry.Queue) error {
	sink, err := telemetry.NewSink(settings.SinkName, src)
	if err != nil {
		return err
	}
	telemetry.UserAgentVersion = currentVersion()
	return telemetry.Flush(context.Background(), q, sink, time.Now)
}
