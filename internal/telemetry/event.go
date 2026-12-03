// Package telemetry records one event per hook run in a local queue and
// delivers queued events to the configured sink (docs/adr/0005, 0006).
// The event format is docs/telemetry-event.schema.json.
package telemetry

import (
	"encoding/json"
	"time"
)

// SchemaVersion is the version of docs/telemetry-event.schema.json the events follow.
const SchemaVersion = 1

// ToolName identifies this producer in tool.name.
const ToolName = "git-commit-sentinel"

// Outcomes of a hook run.
const (
	OutcomePassed   = "passed"
	OutcomeWarned   = "warned"
	OutcomeRejected = "rejected"
)

// Event is one hook run, as queued and sent.
type Event struct {
	SchemaVersion int         `json:"schema_version"`
	EventID       string      `json:"event_id"`
	TS            string      `json:"ts"`
	Actor         Actor       `json:"actor"`
	Repo          Repo        `json:"repo"`
	Result        Result      `json:"result"`
	Tool          Tool        `json:"tool"`
	Environment   Environment `json:"environment"`
}

// Actor is who committed, from which installation.
type Actor struct {
	Email          string `json:"email"`
	InstallationID string `json:"installation_id"`
}

// Repo is the repository, in clear only when it is a shared remote.
type Repo struct {
	Kind string `json:"kind"`
	Host string `json:"host,omitempty"`
	Path string `json:"path,omitempty"`
}

// Result is the outcome and the rules that fired.
type Result struct {
	Outcome  string    `json:"outcome"`
	Findings []Finding `json:"findings"`
}

// Finding is one rule that fired, at level "warn" or "error".
type Finding struct {
	Rule  string `json:"rule"`
	Level string `json:"level"`
}

// Tool is the producer.
type Tool struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// Environment is the machine the hook ran on.
type Environment struct {
	GitVersion string `json:"git_version"`
	OS         string `json:"os"`
	Arch       string `json:"arch"`
}

// Run describes one hook run; NewEvent turns it into an Event.
type Run struct {
	EventID        string
	At             time.Time
	Email          string
	InstallationID string
	RemoteURL      string
	Findings       []Finding
	ToolVersion    string
	GitVersion     string
	OS, Arch       string
}

// NewEvent builds the event of a run: the outcome follows from the findings.
func NewEvent(r Run) Event {
	findings := make([]Finding, 0, len(r.Findings))
	outcome := OutcomePassed
	for _, f := range r.Findings {
		findings = append(findings, f)
		if f.Level == "error" {
			outcome = OutcomeRejected
		} else if outcome == OutcomePassed {
			outcome = OutcomeWarned
		}
	}
	return Event{
		SchemaVersion: SchemaVersion,
		EventID:       r.EventID,
		TS:            r.At.UTC().Format(time.RFC3339),
		Actor:         Actor{Email: r.Email, InstallationID: r.InstallationID},
		Repo:          ClassifyRemote(r.RemoteURL),
		Result:        Result{Outcome: outcome, Findings: findings},
		Tool:          Tool{Name: ToolName, Version: r.ToolVersion},
		Environment:   Environment{GitVersion: r.GitVersion, OS: r.OS, Arch: r.Arch},
	}
}

// Line is the event as one queue line, without the trailing newline.
func (e Event) Line() []byte {
	b, _ := json.Marshal(e) // only strings and ints: cannot fail
	return b
}
