package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/blue-noah/git-commit-sentinel/internal/telemetry"
)

// captureDebug turns debugging on (or off) and returns the debug output.
func captureDebug(t *testing.T, on bool) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	original := debugSink
	debugSink = &buf
	t.Cleanup(func() { debugSink = original; debugOut = nil })
	if on {
		t.Setenv(DebugEnv, "1")
	} else {
		t.Setenv(DebugEnv, "")
	}
	return &buf
}

func TestHookDebug(t *testing.T) {
	t.Run("given debugging off when a commit runs then nothing is written", func(t *testing.T) {
		telemetryRepo(t)
		out := captureDebug(t, false)
		runHook([]string{writeCommitMsg(t, "feat: x")})
		if out.Len() != 0 {
			t.Errorf("debug output with debugging off:\n%s", out)
		}
	})
	t.Run("given an override and no sink when a commit runs then rules, origins and inactive telemetry are shown", func(t *testing.T) {
		telemetryRepo(t)
		gitConfig(t, "--global", "commitsentinel.rules.header-length", "error")
		out := captureDebug(t, true)
		runHook([]string{writeCommitMsg(t, "feat: x")})
		for _, want := range []string{
			"debug: version ", "debug: rule header-length: error", "debug: rule type: error",
			"debug: commitsentinel.rules.header-length = error (~/.gitconfig)",
			"debug: 0 findings, errors: false", "debug: telemetry: inactive, commitsentinel.telemetry.sink is not set",
		} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("missing %q in:\n%s", want, out)
			}
		}
	})
	t.Run("given an http sink without a token when a commit runs then the hint and the refused flush are shown", func(t *testing.T) {
		q := telemetryRepo(t)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer srv.Close()
		gitConfig(t, "--global", telemetry.KeySink, "http")
		gitConfig(t, "--global", telemetry.KeyHTTPEndpoint, srv.URL+"/v1/tenants/demo/events")
		t.Setenv(TelemetryTokenEnv, "env-secret-token")
		flushes := countFlushes(t)
		out := captureDebug(t, true)
		runHook([]string{writeCommitMsg(t, "feat: x")})
		for _, want := range []string{
			"debug: telemetry: sink http",
			"commitsentinel.telemetry.http.token is not set (GIT_COMMIT_SENTINEL_TELEMETRY_TOKEN is read only by setup",
			"debug: telemetry: event ", "debug: telemetry: flush failed: endpoint answered HTTP 401",
			"last flush: 1 events, HTTP 401, ok false", "debug: telemetry: 1 events left in the queue",
		} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("missing %q in:\n%s", want, out)
			}
		}
		for _, secret := range []string{"env-secret-token", "Jane.Doe", "jane.doe"} {
			if strings.Contains(strings.ToLower(out.String()), strings.ToLower(secret)) {
				t.Errorf("debug output holds %q:\n%s", secret, out)
			}
		}
		if n, _, _ := q.Stats(); n != 1 || *flushes != 0 {
			t.Errorf("queued %d, detached flushes %d", n, *flushes)
		}
	})
	t.Run("given an http sink with a token when a commit runs then the delivery is shown and the token is not", func(t *testing.T) {
		telemetryRepo(t)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusAccepted)
		}))
		defer srv.Close()
		gitConfig(t, "--global", telemetry.KeySink, "http")
		gitConfig(t, "--global", telemetry.KeyHTTPEndpoint, srv.URL+"/v1/tenants/demo/events")
		gitConfig(t, "--global", telemetry.KeyHTTPToken, "config-secret-token")
		out := captureDebug(t, true)
		runHook([]string{writeCommitMsg(t, "bad message")})
		got := out.String()
		if !strings.Contains(got, "commitsentinel.telemetry.http.token is set") ||
			!strings.Contains(got, "last flush: 1 events, HTTP 202, ok true") ||
			!strings.Contains(got, "0 events left in the queue") || !strings.Contains(got, "errors: true") {
			t.Errorf("debug output:\n%s", got)
		}
		if strings.Contains(got, "config-secret-token") {
			t.Errorf("debug output holds the token:\n%s", got)
		}
	})
}
