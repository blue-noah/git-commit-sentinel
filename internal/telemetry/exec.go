package telemetry

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"

	"github.com/blue-noah/git-commit-sentinel/internal/config"
)

func init() { register("exec", newExecSink) }

type execSink struct {
	path string
}

func newExecSink(src config.Source) (Sink, error) {
	path, err := required(src, KeyExecPath)
	if err != nil {
		return nil, err
	}
	return execSink{path: path}, nil
}

func (s execSink) Name() string { return "exec" }

// Program is shown by doctor.
func (s execSink) Program() string { return s.path }

// Send pipes the batch to the program's stdin, with the trace context in
// TRACEPARENT (the OpenTelemetry convention for environment propagation).
func (s execSink) Send(ctx context.Context, batch []byte, traceparent string) (string, error) {
	cmd := exec.CommandContext(ctx, s.path)
	cmd.Stdin = bytes.NewReader(batch)
	cmd.Env = append(os.Environ(), "TRACEPARENT="+traceparent)
	err := cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return "exit 0", nil
	case errors.As(err, &exitErr):
		outcome := fmt.Sprintf("exit %d", exitErr.ExitCode())
		return outcome, fmt.Errorf("%s ended with %s", s.path, outcome)
	default:
		return "not started", err
	}
}
