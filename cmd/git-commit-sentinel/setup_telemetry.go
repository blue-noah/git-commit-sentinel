package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/blue-noah/git-commit-sentinel/internal/config"
	"github.com/blue-noah/git-commit-sentinel/internal/gitcli"
	"github.com/blue-noah/git-commit-sentinel/internal/telemetry"
)

// TelemetryTokenEnv carries the http sink token to setup, so it never
// appears on the command line (shell history, process list).
const TelemetryTokenEnv = "GIT_COMMIT_SENTINEL_TELEMETRY_TOKEN"

// telemetryFlags are setup's telemetry options as given on the command line.
type telemetryFlags struct {
	sink, endpoint, execPath string
	tokenStdin               bool
}

func (f telemetryFlags) given() bool {
	return f.sink != "" || f.endpoint != "" || f.execPath != "" || f.tokenStdin
}

// telemetryPlan is what setup writes: values to set and keys to unset.
type telemetryPlan struct {
	set   map[string]string
	unset []string
}

// planTelemetry turns the flags into a plan, reading the token from stdin
// or TelemetryTokenEnv. It writes nothing.
func planTelemetry(f telemetryFlags, stdin io.Reader) (telemetryPlan, error) {
	if !f.given() {
		return telemetryPlan{}, nil
	}
	sink := strings.ToLower(strings.TrimSpace(f.sink))
	if (f.endpoint != "" || f.tokenStdin) && sink != "http" {
		return telemetryPlan{}, errors.New("-telemetry-endpoint and -telemetry-token-stdin require -telemetry-sink http")
	}
	if f.execPath != "" && sink != "exec" {
		return telemetryPlan{}, errors.New("-telemetry-exec requires -telemetry-sink exec")
	}
	switch sink {
	case "off":
		return telemetryPlan{set: map[string]string{telemetry.KeyTelemetry: "off"}}, nil
	case "http":
		plan := telemetryPlan{set: map[string]string{telemetry.KeySink: sink}, unset: []string{telemetry.KeyTelemetry}}
		if f.endpoint != "" {
			plan.set[telemetry.KeyHTTPEndpoint] = strings.TrimSpace(f.endpoint)
		}
		token, err := readToken(f.tokenStdin, stdin)
		if err != nil {
			return telemetryPlan{}, err
		}
		if token != "" {
			plan.set[telemetry.KeyHTTPToken] = token
		}
		return plan, nil
	case "exec":
		plan := telemetryPlan{set: map[string]string{telemetry.KeySink: sink}, unset: []string{telemetry.KeyTelemetry}}
		if f.execPath != "" {
			plan.set[telemetry.KeyExecPath] = strings.TrimSpace(f.execPath)
		}
		return plan, nil
	default:
		return telemetryPlan{}, fmt.Errorf("invalid -telemetry-sink %q: must be http, exec or off", f.sink)
	}
}

func readToken(fromStdin bool, stdin io.Reader) (string, error) {
	if !fromStdin {
		return strings.TrimSpace(os.Getenv(TelemetryTokenEnv)), nil
	}
	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("reading the telemetry token from stdin: %w", err)
	}
	if line = strings.TrimSpace(line); line == "" {
		return "", errors.New("-telemetry-token-stdin: no token on stdin")
	}
	return line, nil
}

// overlay reads the plan's values first, then the target scope's config,
// so a plan is checked together with what it leaves in place.
type overlay struct {
	plan telemetryPlan
	base config.Source
}

func (o overlay) Get(key string) (string, bool, error) {
	if v, ok := o.plan.set[key]; ok {
		return v, true, nil
	}
	for _, k := range o.plan.unset {
		if k == key {
			return "", false, nil
		}
	}
	return o.base.Get(key)
}

// checkTelemetryPlan builds the sink the plan would configure, with the
// same rules the hook and doctor apply.
func checkTelemetryPlan(plan telemetryPlan, scope gitcli.Scope) error {
	name, ok := plan.set[telemetry.KeySink]
	if !ok {
		return nil
	}
	_, err := telemetry.NewSink(name, overlay{plan: plan, base: gitcli.ConfigSource{Scope: scope}})
	return err
}

// applyTelemetry writes the plan; the token is never printed.
func applyTelemetry(plan telemetryPlan, scope gitcli.Scope) error {
	for _, key := range plan.unset {
		if err := gitcli.ConfigUnset(scope, key); err != nil {
			return err
		}
	}
	for _, key := range []string{telemetry.KeyTelemetry, telemetry.KeySink, telemetry.KeyHTTPEndpoint, telemetry.KeyHTTPToken, telemetry.KeyExecPath} {
		value, ok := plan.set[key]
		if !ok {
			continue
		}
		if err := gitcli.ConfigSet(scope, key, value); err != nil {
			return err
		}
		if key == telemetry.KeyHTTPToken {
			value = "(hidden)"
		}
		fmt.Printf("set %s = %s\n", key, value)
	}
	return nil
}
