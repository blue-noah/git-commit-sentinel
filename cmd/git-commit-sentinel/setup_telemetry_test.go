package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blue-noah/git-commit-sentinel/internal/telemetry"
)

// globalConfig returns a key of the sandboxed global config, "" when unset.
func globalConfig(t *testing.T, key string) string {
	t.Helper()
	out, _ := exec.Command("git", "config", "--global", "--get", key).Output()
	return strings.TrimSpace(string(out))
}

// withStdin makes os.Stdin read content for the duration of the test.
func withStdin(t *testing.T, content string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdin
	os.Stdin = f
	t.Cleanup(func() { os.Stdin = original; _ = f.Close() })
}

// setupOutput runs setup and returns its exit code and stdout.
func setupOutput(t *testing.T, args ...string) (int, string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdout
	os.Stdout = w
	code := runSetup(args)
	os.Stdout = original
	_ = w.Close()
	out, _ := io.ReadAll(r)
	return code, string(out)
}

func setupSandbox(t *testing.T) {
	t.Helper()
	requireGit(t)
	sandboxHome(t)
	fakeBinaryOnPath(t)
	t.Setenv(TelemetryTokenEnv, "")
}

func TestSetupTelemetry(t *testing.T) {
	const endpoint = "https://collector.example.com/v1/tenants/demo/events"

	t.Run("given an http sink with endpoint and token in the environment when setting up then all three are stored and the token is not printed", func(t *testing.T) {
		setupSandbox(t)
		t.Setenv(TelemetryTokenEnv, "secret-token")
		code, out := setupOutput(t, "-telemetry-sink", "http", "-telemetry-endpoint", endpoint)
		if code != 0 {
			t.Fatalf("runSetup = %d, output:\n%s", code, out)
		}
		if globalConfig(t, telemetry.KeySink) != "http" || globalConfig(t, telemetry.KeyHTTPEndpoint) != endpoint || globalConfig(t, telemetry.KeyHTTPToken) != "secret-token" {
			t.Error("telemetry settings not stored")
		}
		if strings.Contains(out, "secret-token") || !strings.Contains(out, telemetry.KeyHTTPToken+" = (hidden)") {
			t.Errorf("output:\n%s", out)
		}
	})
	t.Run("given -telemetry-token-stdin when setting up then the token is read from stdin", func(t *testing.T) {
		setupSandbox(t)
		t.Setenv(TelemetryTokenEnv, "from-env")
		withStdin(t, "from-stdin\n")
		if code := runSetup([]string{"-telemetry-sink", "http", "-telemetry-endpoint", endpoint, "-telemetry-token-stdin"}); code != 0 {
			t.Fatalf("runSetup = %d", code)
		}
		if got := globalConfig(t, telemetry.KeyHTTPToken); got != "from-stdin" {
			t.Errorf("token = %q", got)
		}
	})
	t.Run("given an empty stdin when reading the token then setup is rejected", func(t *testing.T) {
		setupSandbox(t)
		withStdin(t, "")
		if code := runSetup([]string{"-telemetry-sink", "http", "-telemetry-endpoint", endpoint, "-telemetry-token-stdin"}); code != 2 {
			t.Errorf("runSetup = %d, want 2", code)
		}
	})
	t.Run("given a configured endpoint when only the token changes then the endpoint is kept", func(t *testing.T) {
		setupSandbox(t)
		gitConfig(t, "--global", telemetry.KeyHTTPEndpoint, endpoint)
		t.Setenv(TelemetryTokenEnv, "rotated")
		if code := runSetup([]string{"-telemetry-sink", "http"}); code != 0 {
			t.Fatalf("runSetup = %d", code)
		}
		if globalConfig(t, telemetry.KeyHTTPEndpoint) != endpoint || globalConfig(t, telemetry.KeyHTTPToken) != "rotated" {
			t.Error("endpoint lost or token not rotated")
		}
	})
	t.Run("given an http sink without any endpoint when setting up then nothing is written", func(t *testing.T) {
		setupSandbox(t)
		if code := runSetup([]string{"-telemetry-sink", "http"}); code != 1 {
			t.Errorf("runSetup = %d, want 1", code)
		}
		if globalConfig(t, "core.hooksPath") != "" || globalConfig(t, telemetry.KeySink) != "" {
			t.Error("setup wrote config despite the rejected telemetry settings")
		}
	})
	t.Run("given a plain http endpoint on a remote host when setting up then it is rejected", func(t *testing.T) {
		setupSandbox(t)
		if code := runSetup([]string{"-telemetry-sink", "http", "-telemetry-endpoint", "http://collector.example.com/x"}); code != 1 {
			t.Errorf("runSetup = %d, want 1", code)
		}
	})
	t.Run("given an exec sink when setting up then the program is stored and a previous opt-out cleared", func(t *testing.T) {
		setupSandbox(t)
		gitConfig(t, "--global", telemetry.KeyTelemetry, "off")
		if code := runSetup([]string{"-telemetry-sink", "exec", "-telemetry-exec", "/usr/local/bin/ship"}); code != 0 {
			t.Fatalf("runSetup = %d", code)
		}
		if globalConfig(t, telemetry.KeySink) != "exec" || globalConfig(t, telemetry.KeyExecPath) != "/usr/local/bin/ship" || globalConfig(t, telemetry.KeyTelemetry) != "" {
			t.Error("exec sink not configured or opt-out kept")
		}
	})
	t.Run("given -telemetry-sink off when setting up then the user opts out", func(t *testing.T) {
		setupSandbox(t)
		if code := runSetup([]string{"-telemetry-sink", "off"}); code != 0 {
			t.Fatalf("runSetup = %d", code)
		}
		if globalConfig(t, telemetry.KeyTelemetry) != "off" {
			t.Error("opt-out not stored")
		}
	})
	t.Run("given a local scope when setting up then the settings go to the repository", func(t *testing.T) {
		setupSandbox(t)
		tempRepo(t)
		if code := runSetup([]string{"-scope", "local", "-telemetry-sink", "exec", "-telemetry-exec", "/bin/ship"}); code != 0 {
			t.Fatalf("runSetup = %d", code)
		}
		out, _ := exec.Command("git", "config", "--local", "--get", telemetry.KeySink).Output()
		if strings.TrimSpace(string(out)) != "exec" || globalConfig(t, telemetry.KeySink) != "" {
			t.Error("sink not stored in the local config only")
		}
	})
	for _, c := range []struct {
		name string
		args []string
	}{
		{"given an unknown sink when setting up then it is a usage error", []string{"-telemetry-sink", "kafka"}},
		{"given an endpoint without the http sink when setting up then it is a usage error", []string{"-telemetry-endpoint", endpoint}},
		{"given an exec program with the http sink when setting up then it is a usage error", []string{"-telemetry-sink", "http", "-telemetry-exec", "/bin/ship"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			setupSandbox(t)
			if code := runSetup(c.args); code != 2 {
				t.Errorf("runSetup = %d, want 2", code)
			}
		})
	}
	t.Run("given a local scope outside a repository when setting up then it is rejected", func(t *testing.T) {
		setupSandbox(t)
		wd, _ := os.Getwd()
		t.Cleanup(func() { _ = os.Chdir(wd) })
		if err := os.Chdir(t.TempDir()); err != nil {
			t.Fatal(err)
		}
		if code := runSetup([]string{"-scope", "local"}); code != 1 {
			t.Errorf("runSetup = %d, want 1", code)
		}
	})
}
