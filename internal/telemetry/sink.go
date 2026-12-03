package telemetry

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/blue-noah/git-commit-sentinel/internal/config"
)

// Configuration keys (ADR 0005), all in git config.
const (
	KeyTelemetry    = "commitsentinel.telemetry"
	KeySink         = "commitsentinel.telemetry.sink"
	KeyHTTPEndpoint = "commitsentinel.telemetry.http.endpoint"
	KeyHTTPToken    = "commitsentinel.telemetry.http.token"
	KeyExecPath     = "commitsentinel.telemetry.exec.path"
)

// ConfigSections are the git config sections telemetry settings live in.
var ConfigSections = []string{"commitsentinel.telemetry", "commitsentinel.telemetry.http", "commitsentinel.telemetry.exec"}

// Sink delivers one batch: a JSON array of events. Send returns a short
// description of the outcome (an HTTP status, an exit code) for last-flush.json,
// and an error when the batch was not delivered.
type Sink interface {
	Name() string
	Send(ctx context.Context, batch []byte, traceparent string) (outcome string, err error)
}

var sinks = map[string]func(config.Source) (Sink, error){}

// register makes a sink selectable by name in commitsentinel.telemetry.sink.
func register(name string, build func(config.Source) (Sink, error)) { sinks[name] = build }

// SinkNames lists the available sinks.
func SinkNames() []string {
	names := make([]string, 0, len(sinks))
	for n := range sinks {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// Settings is the telemetry configuration in effect.
type Settings struct {
	// Off is true when the user opted out (commitsentinel.telemetry = off).
	Off bool
	// SinkName is empty while no sink is configured: telemetry is inactive.
	SinkName string
}

// Active reports whether hook runs are recorded.
func (s Settings) Active() bool { return !s.Off && s.SinkName != "" }

// LoadSettings reads the opt-out and the sink name; the opt-out is read first.
func LoadSettings(src config.Source) (Settings, error) {
	v, ok, err := src.Get(KeyTelemetry)
	if err != nil {
		return Settings{}, err
	}
	if ok && strings.EqualFold(strings.TrimSpace(v), "off") {
		return Settings{Off: true}, nil
	}
	name, _, err := src.Get(KeySink)
	if err != nil {
		return Settings{}, err
	}
	return Settings{SinkName: strings.TrimSpace(name)}, nil
}

// NewSink builds the configured sink and checks its settings.
func NewSink(name string, src config.Source) (Sink, error) {
	build, ok := sinks[name]
	if !ok {
		return nil, fmt.Errorf("%s is %q, must be one of %s", KeySink, name, strings.Join(SinkNames(), ", "))
	}
	return build(src)
}

func required(src config.Source, key string) (string, error) {
	v, ok, err := src.Get(key)
	if err != nil {
		return "", err
	}
	if v = strings.TrimSpace(v); !ok || v == "" {
		return "", fmt.Errorf("%s is not set", key)
	}
	return v, nil
}
