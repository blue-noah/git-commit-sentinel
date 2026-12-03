package telemetry

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// mapSource is a config.Source over a map.
type mapSource map[string]string

func (m mapSource) Get(key string) (string, bool, error) {
	v, ok := m[key]
	return v, ok, nil
}

type failingSource struct{ failKey string }

func (f failingSource) Get(key string) (string, bool, error) {
	if key == f.failKey {
		return "", false, errors.New("git config broken")
	}
	return "x", true, nil
}

// TestMain lets the test binary act as an exec sink program: with
// SINK_HELPER_OUT set it copies stdin and TRACEPARENT there and exits with
// SINK_HELPER_EXIT.
func TestMain(m *testing.M) {
	if out := os.Getenv("SINK_HELPER_OUT"); out != "" {
		batch, _ := io.ReadAll(os.Stdin)
		os.WriteFile(out, []byte(os.Getenv("TRACEPARENT")+"\n"+string(batch)), 0o600)
		code, _ := strconv.Atoi(os.Getenv("SINK_HELPER_EXIT"))
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func TestLoadSettings(t *testing.T) {
	cases := []struct {
		name   string
		src    mapSource
		want   Settings
		active bool
	}{
		{"given nothing configured when loading then telemetry is inactive", mapSource{}, Settings{}, false},
		{"given a sink when loading then telemetry is active", mapSource{KeySink: " http "}, Settings{SinkName: "http"}, true},
		{"given a sink and the opt-out when loading then telemetry is off", mapSource{KeySink: "http", KeyTelemetry: "OFF"}, Settings{Off: true}, false},
		{"given another telemetry value when loading then it is not an opt-out", mapSource{KeySink: "exec", KeyTelemetry: "on"}, Settings{SinkName: "exec"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := LoadSettings(c.src)
			if err != nil || got != c.want || got.Active() != c.active {
				t.Errorf("LoadSettings() = %+v (active %v), %v", got, got.Active(), err)
			}
		})
	}
	for _, key := range []string{KeyTelemetry, KeySink} {
		t.Run("given git config failing on "+key+" when loading then it fails", func(t *testing.T) {
			if _, err := LoadSettings(failingSource{key}); err == nil {
				t.Error("LoadSettings() succeeded")
			}
		})
	}
}

func TestNewSink(t *testing.T) {
	cases := []struct {
		name    string
		sink    string
		src     mapSource
		wantErr string
	}{
		{"given an unknown sink when building then the choices are named", "kafka", mapSource{}, "exec, http"},
		{"given http without endpoint when building then it fails", "http", mapSource{}, KeyHTTPEndpoint + " is not set"},
		{"given a plain http remote endpoint when building then it is refused", "http", mapSource{KeyHTTPEndpoint: "http://collector.example.com/v1"}, "https://"},
		{"given a relative endpoint when building then it is refused", "http", mapSource{KeyHTTPEndpoint: "/v1/events"}, "not a URL"},
		{"given an https endpoint when building then it is accepted", "http", mapSource{KeyHTTPEndpoint: "https://collector.example.com/v1"}, ""},
		{"given http on localhost when building then it is accepted", "http", mapSource{KeyHTTPEndpoint: "http://localhost:18473/v1"}, ""},
		{"given http on 127.0.0.1 when building then it is accepted", "http", mapSource{KeyHTTPEndpoint: "http://127.0.0.1:18473/v1"}, ""},
		{"given http on ::1 when building then it is accepted", "http", mapSource{KeyHTTPEndpoint: "http://[::1]:18473/v1"}, ""},
		{"given exec without a program when building then it fails", "exec", mapSource{KeyExecPath: "  "}, KeyExecPath + " is not set"},
		{"given exec with a program when building then it is accepted", "exec", mapSource{KeyExecPath: "/usr/local/bin/ship"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, err := NewSink(c.sink, c.src)
			if c.wantErr == "" && (err != nil || s.Name() != c.sink) {
				t.Errorf("NewSink() = %v, %v", s, err)
			}
			if c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)) {
				t.Errorf("NewSink() error = %v, want %q", err, c.wantErr)
			}
		})
	}
	t.Run("given git config failing on the endpoint or token when building then it fails", func(t *testing.T) {
		if _, err := NewSink("http", failingSource{KeyHTTPEndpoint}); err == nil {
			t.Error("endpoint error ignored")
		}
		if _, err := NewSink("http", tokenFails{}); err == nil {
			t.Error("token error ignored")
		}
	})
}

type tokenFails struct{}

func (tokenFails) Get(key string) (string, bool, error) {
	if key == KeyHTTPToken {
		return "", false, errors.New("broken")
	}
	return "https://collector.example.com/v1", true, nil
}

func TestHTTPSink(t *testing.T) {
	var got *http.Request
	var body []byte
	status := http.StatusAccepted
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(status)
	}))
	defer srv.Close()
	original := httpClient
	httpClient = srv.Client()
	defer func() { httpClient = original }()

	t.Run("given an accepting endpoint when sending then the batch arrives with its headers", func(t *testing.T) {
		s, _ := NewSink("http", mapSource{KeyHTTPEndpoint: srv.URL + "/v1/tenants/a/events", KeyHTTPToken: " tok "})
		outcome, err := s.Send(context.Background(), []byte(`[{}]`), "00-abc-def-01")
		if err != nil || outcome != "HTTP 202" {
			t.Fatalf("Send() = %q, %v", outcome, err)
		}
		if got.Header.Get("Authorization") != "Bearer tok" || got.Header.Get("traceparent") != "00-abc-def-01" ||
			got.Header.Get("Content-Type") != "application/json" || !strings.HasPrefix(got.Header.Get("User-Agent"), "git-commit-sentinel/") ||
			string(body) != `[{}]` || got.URL.Path != "/v1/tenants/a/events" {
			t.Errorf("request = %v %v, body %s", got.URL, got.Header, body)
		}
	})
	t.Run("given no token when sending then no Authorization header is sent", func(t *testing.T) {
		s, _ := NewSink("http", mapSource{KeyHTTPEndpoint: srv.URL})
		s.Send(context.Background(), []byte(`[]`), "tp")
		if got.Header.Get("Authorization") != "" {
			t.Errorf("Authorization = %q", got.Header.Get("Authorization"))
		}
	})
	t.Run("given a failing endpoint when sending then the status is the outcome and an error", func(t *testing.T) {
		status = http.StatusServiceUnavailable
		defer func() { status = http.StatusAccepted }()
		s, _ := NewSink("http", mapSource{KeyHTTPEndpoint: srv.URL})
		if outcome, err := s.Send(context.Background(), []byte(`[]`), "tp"); err == nil || outcome != "HTTP 503" {
			t.Errorf("Send() = %q, %v", outcome, err)
		}
	})
	t.Run("given an unreachable endpoint when sending then there is no response", func(t *testing.T) {
		s, _ := NewSink("http", mapSource{KeyHTTPEndpoint: "https://127.0.0.1:1/v1"})
		if outcome, err := s.Send(context.Background(), []byte(`[]`), "tp"); err == nil || outcome != "no response" {
			t.Errorf("Send() = %q, %v", outcome, err)
		}
	})
	t.Run("given a method-breaking endpoint when sending then the request is not built", func(t *testing.T) {
		s := httpSink{endpoint: "https://a\x7f/"}
		if outcome, err := s.Send(context.Background(), nil, "tp"); err == nil || outcome != "request not built" {
			t.Errorf("Send() = %q, %v", outcome, err)
		}
	})
}

func TestExecSink(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Run("given a program that succeeds when sending then it gets the batch and the trace context", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "out")
		t.Setenv("SINK_HELPER_OUT", out)
		s, _ := NewSink("exec", mapSource{KeyExecPath: self})
		outcome, err := s.Send(context.Background(), []byte(`[{"a":1}]`), "00-tp-01")
		data, _ := os.ReadFile(out)
		if err != nil || outcome != "exit 0" || string(data) != "00-tp-01\n[{\"a\":1}]" {
			t.Errorf("Send() = %q, %v; program saw %q", outcome, err, data)
		}
	})
	t.Run("given a program that fails when sending then the exit code is the outcome", func(t *testing.T) {
		t.Setenv("SINK_HELPER_OUT", filepath.Join(t.TempDir(), "out"))
		t.Setenv("SINK_HELPER_EXIT", "3")
		s, _ := NewSink("exec", mapSource{KeyExecPath: self})
		if outcome, err := s.Send(context.Background(), []byte(`[]`), "tp"); err == nil || outcome != "exit 3" {
			t.Errorf("Send() = %q, %v", outcome, err)
		}
	})
	t.Run("given a missing program when sending then it is not started", func(t *testing.T) {
		s, _ := NewSink("exec", mapSource{KeyExecPath: filepath.Join(t.TempDir(), "missing")})
		if outcome, err := s.Send(context.Background(), []byte(`[]`), "tp"); err == nil || outcome != "not started" {
			t.Errorf("Send() = %q, %v", outcome, err)
		}
	})
	t.Run("given an exec sink when describing then the program is shown", func(t *testing.T) {
		if p := (execSink{path: "/x"}).Program(); p != "/x" {
			t.Errorf("Program() = %q", p)
		}
		if e := (httpSink{endpoint: "https://x"}).Endpoint(); e != "https://x" {
			t.Errorf("Endpoint() = %q", e)
		}
	})
}
