package telemetry

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"testing"
	"time"
)

func sampleRun() Run {
	return Run{
		EventID: NewEventID(), At: time.Date(2026, 12, 3, 10, 0, 0, 0, time.FixedZone("CET", 3600)),
		Email: "jane.doe@example.com", InstallationID: NewEventID(), RemoteURL: "git@github.com:Blue-Noah/Repo.git",
		ToolVersion: "0.4.0", GitVersion: "2.52.0", OS: "darwin", Arch: "arm64",
	}
}

func TestNewEvent(t *testing.T) {
	cases := []struct {
		name     string
		findings []Finding
		want     string
	}{
		{"given no findings when building the event then it passed", nil, OutcomePassed},
		{"given only warnings when building the event then it warned", []Finding{{"type", "warn"}}, OutcomeWarned},
		{"given an error after a warning when building the event then it was rejected", []Finding{{"type", "warn"}, {"format", "error"}}, OutcomeRejected},
		{"given an error before a warning when building the event then it stays rejected", []Finding{{"format", "error"}, {"type", "warn"}}, OutcomeRejected},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := sampleRun()
			r.Findings = c.findings
			e := NewEvent(r)
			if e.Result.Outcome != c.want || len(e.Result.Findings) != len(c.findings) {
				t.Errorf("result = %+v, want outcome %s", e.Result, c.want)
			}
		})
	}
	t.Run("given a run when building the event then the fields follow the run", func(t *testing.T) {
		r := sampleRun()
		e := NewEvent(r)
		want := Event{
			SchemaVersion: 1, EventID: r.EventID, TS: "2026-12-03T09:00:00Z",
			Actor:       Actor{Email: r.Email, InstallationID: r.InstallationID},
			Repo:        Repo{Kind: RepoRemote, Host: "github.com", Path: "blue-noah/repo"},
			Result:      Result{Outcome: OutcomePassed, Findings: []Finding{}},
			Tool:        Tool{Name: "git-commit-sentinel", Version: "0.4.0"},
			Environment: Environment{GitVersion: "2.52.0", OS: "darwin", Arch: "arm64"},
		}
		got, _ := json.Marshal(e)
		exp, _ := json.Marshal(want)
		if string(got) != string(exp) || string(e.Line()) != string(exp) {
			t.Errorf("event = %s\nwant    %s", got, exp)
		}
	})
}

// TestEventMatchesSchema checks events against docs/telemetry-event.schema.json:
// the same property names at every level, and the schema's patterns.
func TestEventMatchesSchema(t *testing.T) {
	raw, err := os.ReadFile("../../docs/telemetry-event.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	for _, remote := range []string{"git@github.com:blue-noah/repo.git", "ssh://git@bitbucket.example.com:7999/~jdoe/x.git", ""} {
		r := sampleRun()
		r.RemoteURL = remote
		r.Findings = []Finding{{"type", "error"}}
		var event map[string]any
		if err := json.Unmarshal(NewEvent(r).Line(), &event); err != nil {
			t.Fatal(err)
		}
		checkObject(t, "event", schema, schema, event)
	}
}

func checkObject(t *testing.T, at string, root, schema map[string]any, value map[string]any) {
	t.Helper()
	props, _ := schema["properties"].(map[string]any)
	for _, req := range schema["required"].([]any) {
		if _, ok := value[req.(string)]; !ok {
			t.Errorf("%s: required %s missing", at, req)
		}
	}
	for key, v := range value {
		sub, ok := props[key].(map[string]any)
		if !ok {
			t.Errorf("%s: %s is not in the schema", at, key)
			continue
		}
		if ref, ok := sub["$ref"].(string); ok {
			sub = root["$defs"].(map[string]any)[ref[len("#/$defs/"):]].(map[string]any)
		}
		checkValue(t, at+"."+key, root, sub, v)
	}
}

func checkValue(t *testing.T, at string, root, schema map[string]any, v any) {
	t.Helper()
	switch val := v.(type) {
	case map[string]any:
		checkObject(t, at, root, schema, val)
	case []any:
		for _, item := range val {
			checkValue(t, at+"[]", root, schema["items"].(map[string]any), item)
		}
	case string:
		if p, ok := schema["pattern"].(string); ok && !regexp.MustCompile(p).MatchString(val) {
			t.Errorf("%s = %q does not match %s", at, val, p)
		}
		if enum, ok := schema["enum"].([]any); ok && !slices.Contains(enum, any(val)) {
			t.Errorf("%s = %q not in %v", at, val, enum)
		}
	}
}
