package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blue-noah/git-commit-sentinel/internal/telemetry"
)

// The test binary must never start itself as a detached flush.
func init() { startFlush = func() error { return nil } }

func gitConfig(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"config"}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git config %v: %v (%s)", args, err, out)
	}
}

// telemetryRepo is a sandboxed repository with an author and an origin.
func telemetryRepo(t *testing.T) telemetry.Queue {
	t.Helper()
	sandboxHome(t)
	tempRepo(t)
	gitConfig(t, "user.email", "Jane.Doe@Example.com")
	gitConfig(t, "user.name", "Jane Doe")
	gitConfig(t, "remote.origin.url", "git@github.com:blue-noah/demo.git")
	dir, err := telemetry.DefaultDir()
	if err != nil {
		t.Fatal(err)
	}
	return telemetry.Queue{Dir: dir}
}

func countFlushes(t *testing.T) *int {
	t.Helper()
	n := 0
	original := startFlush
	startFlush = func() error { n++; return nil }
	t.Cleanup(func() { startFlush = original })
	return &n
}

func queuedEvents(t *testing.T, q telemetry.Queue) []telemetry.Event {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(q.Dir, "telemetry-queue.ndjson"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var events []telemetry.Event
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var e telemetry.Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("queue line %q: %v", line, err)
		}
		events = append(events, e)
	}
	return events
}

func TestHookTelemetry(t *testing.T) {
	t.Run("given a configured sink when a commit is rejected then its event is queued and a flush started", func(t *testing.T) {
		q := telemetryRepo(t)
		gitConfig(t, "--global", telemetry.KeySink, "exec")
		gitConfig(t, "--global", telemetry.KeyExecPath, "/bin/true")
		flushes := countFlushes(t)
		if code := runHook([]string{writeCommitMsg(t, "bad message")}); code != 1 {
			t.Fatalf("runHook() = %d, want 1", code)
		}
		events := queuedEvents(t, q)
		if len(events) != 1 || *flushes != 1 {
			t.Fatalf("events %d, flushes %d", len(events), *flushes)
		}
		e := events[0]
		if e.Actor.Email != "Jane.Doe@Example.com" || e.Repo != (telemetry.Repo{Kind: "remote", Host: "github.com", Path: "blue-noah/demo"}) ||
			e.Result.Outcome != telemetry.OutcomeRejected || len(e.Result.Findings) == 0 || e.Tool.Name != "git-commit-sentinel" ||
			e.Environment.GitVersion == "" || e.Environment.GitVersion == "unknown" {
			t.Errorf("event = %+v", e)
		}
		id, _ := q.InstallationID()
		if e.Actor.InstallationID != id {
			t.Errorf("installation id %s, stored %s", e.Actor.InstallationID, id)
		}
	})
	t.Run("given a passing commit when recording then the outcome is passed with no findings", func(t *testing.T) {
		q := telemetryRepo(t)
		gitConfig(t, "--global", telemetry.KeySink, "exec")
		runHook([]string{writeCommitMsg(t, "feat: add telemetry")})
		if events := queuedEvents(t, q); len(events) != 1 || events[0].Result.Outcome != "passed" || events[0].Result.Findings == nil {
			t.Errorf("events = %+v", events)
		}
	})
	t.Run("given no sink when a commit runs then nothing is queued or started", func(t *testing.T) {
		q := telemetryRepo(t)
		flushes := countFlushes(t)
		runHook([]string{writeCommitMsg(t, "feat: x")})
		if _, err := os.Stat(q.Dir); !os.IsNotExist(err) || *flushes != 0 {
			t.Errorf("telemetry dir exists (%v) or %d flushes", err, *flushes)
		}
	})
	t.Run("given the opt-out when a commit runs then nothing is queued or started", func(t *testing.T) {
		q := telemetryRepo(t)
		gitConfig(t, "--global", telemetry.KeySink, "exec")
		gitConfig(t, "--global", telemetry.KeyTelemetry, "off")
		flushes := countFlushes(t)
		runHook([]string{writeCommitMsg(t, "feat: x")})
		if _, err := os.Stat(q.Dir); !os.IsNotExist(err) || *flushes != 0 {
			t.Errorf("telemetry dir exists (%v) or %d flushes", err, *flushes)
		}
	})
}

func TestTelemetryFlushCommand(t *testing.T) {
	t.Run("given queued events and a local collector when flushing then it receives them with the token and a trace", func(t *testing.T) {
		q := telemetryRepo(t)
		var got *http.Request
		var body []byte
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got, body = r, must(io.ReadAll(r.Body))
			w.WriteHeader(http.StatusAccepted)
		}))
		defer srv.Close()
		gitConfig(t, "--global", telemetry.KeySink, "http")
		gitConfig(t, "--global", telemetry.KeyHTTPEndpoint, srv.URL+"/v1/tenants/demo/events")
		gitConfig(t, "--global", telemetry.KeyHTTPToken, "tok")
		runHook([]string{writeCommitMsg(t, "feat: one")})
		runHook([]string{writeCommitMsg(t, "fix: two")})
		if code := runTelemetryFlush(nil); code != 0 {
			t.Fatalf("runTelemetryFlush() = %d", code)
		}
		var batch []telemetry.Event
		if err := json.Unmarshal(body, &batch); err != nil || len(batch) != 2 || got.Header.Get("Authorization") != "Bearer tok" || got.Header.Get("traceparent") == "" {
			t.Errorf("batch %s, headers %v, %v", body, got.Header, err)
		}
		if n, _, _ := q.Stats(); n != 0 {
			t.Errorf("%d events still queued", n)
		}
	})
	t.Run("given an unreachable collector when flushing then it fails and keeps the events", func(t *testing.T) {
		q := telemetryRepo(t)
		gitConfig(t, "--global", telemetry.KeySink, "http")
		gitConfig(t, "--global", telemetry.KeyHTTPEndpoint, "http://127.0.0.1:1/v1")
		runHook([]string{writeCommitMsg(t, "feat: one")})
		if code := runTelemetryFlush(nil); code != 1 {
			t.Errorf("runTelemetryFlush() = %d, want 1", code)
		}
		if n, _, _ := q.Stats(); n != 1 {
			t.Errorf("%d events queued, want 1", n)
		}
	})
	t.Run("given an invalid sink when flushing then it fails", func(t *testing.T) {
		telemetryRepo(t)
		gitConfig(t, "--global", telemetry.KeySink, "kafka")
		if code := runTelemetryFlush(nil); code != 1 {
			t.Errorf("runTelemetryFlush() = %d, want 1", code)
		}
	})
	t.Run("given inactive telemetry when flushing then it does nothing", func(t *testing.T) {
		telemetryRepo(t)
		if code := runTelemetryFlush(nil); code != 0 {
			t.Errorf("runTelemetryFlush() = %d, want 0", code)
		}
	})
}

func TestDoctorTelemetry(t *testing.T) {
	results := func() string {
		var b strings.Builder
		for _, r := range checkTelemetry() {
			b.WriteString(r.Level.label() + " " + r.Message + "\n")
		}
		return b.String()
	}
	t.Run("given no sink when checking then telemetry is reported inactive", func(t *testing.T) {
		telemetryRepo(t)
		if got := results(); !strings.Contains(got, "[OK]   inactive") {
			t.Errorf("results:\n%s", got)
		}
	})
	t.Run("given the opt-out when checking then telemetry is reported disabled", func(t *testing.T) {
		telemetryRepo(t)
		gitConfig(t, "--global", telemetry.KeyTelemetry, "off")
		if got := results(); !strings.Contains(got, "disabled") {
			t.Errorf("results:\n%s", got)
		}
	})
	t.Run("given an http sink without endpoint when checking then it fails", func(t *testing.T) {
		telemetryRepo(t)
		gitConfig(t, "--global", telemetry.KeySink, "http")
		if got := results(); !strings.Contains(got, "[FAIL] "+telemetry.KeyHTTPEndpoint+" is not set") {
			t.Errorf("results:\n%s", got)
		}
	})
	t.Run("given a failed delivery when checking then the trace id is shown as a warning", func(t *testing.T) {
		telemetryRepo(t)
		gitConfig(t, "--global", telemetry.KeySink, "http")
		gitConfig(t, "--global", telemetry.KeyHTTPEndpoint, "http://127.0.0.1:1/v1")
		runHook([]string{writeCommitMsg(t, "feat: one")})
		runTelemetryFlush(nil)
		got := results()
		if !strings.Contains(got, "[OK]   sink http -> http://127.0.0.1:1/v1") || !strings.Contains(got, "1 events queued") ||
			!strings.Contains(got, "[WARN] last delivery") || !strings.Contains(got, "trace_id ") {
			t.Errorf("results:\n%s", got)
		}
	})
	t.Run("given a successful delivery with an exec sink when checking then it is ok", func(t *testing.T) {
		telemetryRepo(t)
		gitConfig(t, "--global", telemetry.KeySink, "exec")
		gitConfig(t, "--global", telemetry.KeyExecPath, trueProgram(t))
		runHook([]string{writeCommitMsg(t, "feat: one")})
		runTelemetryFlush(nil)
		got := results()
		if !strings.Contains(got, "sink exec -> ") || !strings.Contains(got, "[OK]   last delivery") || !strings.Contains(got, "exit 0") {
			t.Errorf("results:\n%s", got)
		}
	})
	t.Run("given a full queue when checking then it warns that events are dropped", func(t *testing.T) {
		q := telemetryRepo(t)
		gitConfig(t, "--global", telemetry.KeySink, "exec")
		gitConfig(t, "--global", telemetry.KeyExecPath, "/x")
		os.MkdirAll(q.Dir, 0o700)
		os.WriteFile(filepath.Join(q.Dir, "telemetry-queue.ndjson"), []byte(strings.Repeat("{}\n", telemetry.MaxQueueBytes/3+1)), 0o600)
		if got := results(); !strings.Contains(got, "[WARN] queue full") || !strings.Contains(got, "no delivery attempted yet") {
			t.Errorf("results:\n%s", got)
		}
	})
}

func TestUninstallRemovesTelemetry(t *testing.T) {
	t.Run("given telemetry data and settings when uninstalling globally then both are removed", func(t *testing.T) {
		q := telemetryRepo(t)
		gitConfig(t, "--global", telemetry.KeySink, "http")
		gitConfig(t, "--global", telemetry.KeyHTTPEndpoint, "https://collector.example.com/v1")
		if _, err := q.InstallationID(); err != nil {
			t.Fatal(err)
		}
		if code := runUninstall(nil); code != 0 {
			t.Fatalf("runUninstall() = %d", code)
		}
		if _, err := os.Stat(q.Dir); !os.IsNotExist(err) {
			t.Errorf("telemetry dir still there: %v", err)
		}
		out, _ := exec.Command("git", "config", "--global", "--get-regexp", "^commitsentinel").Output()
		if len(out) != 0 {
			t.Errorf("settings left: %s", out)
		}
	})
}

// trueProgram is a program that reads nothing and exits 0, on every OS.
func trueProgram(t *testing.T) string {
	t.Helper()
	for _, name := range []string{"true", "whoami"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	t.Skip("no true or whoami program")
	return ""
}

func must[T any](v T, _ error) T { return v }
