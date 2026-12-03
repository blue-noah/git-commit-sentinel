package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// FlushTimeout bounds a whole flush (ADR 0005).
const FlushTimeout = 10 * time.Second

const lastFlushFile = "last-flush.json"

// LastFlush is the outcome of the most recent delivery attempt (ADR 0006).
// It holds no personal data and no event content.
type LastFlush struct {
	At      time.Time `json:"at"`
	Sink    string    `json:"sink"`
	Events  int       `json:"events"`
	Outcome string    `json:"outcome"`
	OK      bool      `json:"ok"`
	Error   string    `json:"error,omitempty"`
	TraceID string    `json:"trace_id"`
}

// Flush delivers the live queue and any stale claim, one batch per claimed
// file. A batch that fails goes back to the live queue for the next flush.
func Flush(ctx context.Context, q Queue, sink Sink, now func() time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, FlushTimeout)
	defer cancel()
	claims, err := q.claim(now())
	var errs []error
	if err != nil {
		errs = append(errs, err)
	}
	for _, path := range claims {
		errs = append(errs, q.deliver(ctx, sink, path, now))
	}
	return errors.Join(errs...)
}

func (q Queue) deliver(ctx context.Context, sink Sink, path string, now func() time.Time) error {
	lines, err := readClaim(path)
	if err != nil {
		return err
	}
	if len(lines) == 0 {
		return os.Remove(path)
	}
	batch := append(append([]byte{'['}, bytes.Join(lines, []byte{','})...), ']')
	traceparent, traceID := newTraceparent()
	outcome, sendErr := sink.Send(ctx, batch, traceparent)
	last := LastFlush{At: now().UTC(), Sink: sink.Name(), Events: len(lines), Outcome: outcome, OK: sendErr == nil, TraceID: traceID}
	if sendErr != nil {
		last.Error = sendErr.Error()
	}
	errs := []error{sendErr, q.writeLastFlush(last)}
	if sendErr != nil {
		errs = append(errs, q.requeue(lines))
	}
	errs = append(errs, os.Remove(path))
	return errors.Join(errs...)
}

func (q Queue) writeLastFlush(l LastFlush) error {
	b, _ := json.MarshalIndent(l, "", "  ") // plain fields: cannot fail
	tmp := filepath.Join(q.Dir, lastFlushFile+".tmp")
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(q.Dir, lastFlushFile))
}

// ReadLastFlush returns the last delivery attempt; ok is false when there was none.
func (q Queue) ReadLastFlush() (LastFlush, bool, error) {
	b, err := os.ReadFile(filepath.Join(q.Dir, lastFlushFile))
	if errors.Is(err, os.ErrNotExist) {
		return LastFlush{}, false, nil
	}
	if err != nil {
		return LastFlush{}, false, err
	}
	var l LastFlush
	if err := json.Unmarshal(b, &l); err != nil {
		return LastFlush{}, false, err
	}
	return l, true, nil
}
