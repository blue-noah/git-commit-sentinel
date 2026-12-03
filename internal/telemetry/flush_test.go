package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

type fakeSink struct {
	batches      []string
	traceparents []string
	err          error
}

func (f *fakeSink) Name() string { return "fake" }

func (f *fakeSink) Send(_ context.Context, batch []byte, traceparent string) (string, error) {
	f.batches = append(f.batches, string(batch))
	f.traceparents = append(f.traceparents, traceparent)
	if f.err != nil {
		return "HTTP 503", f.err
	}
	return "HTTP 202", nil
}

func fixedNow() time.Time { return time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC) }

func TestFlush(t *testing.T) {
	ctx := context.Background()
	t.Run("given queued events when the sink accepts them then the queue empties and the attempt is recorded", func(t *testing.T) {
		q := newQueue(t)
		q.Append([]byte(`{"a":1}`))
		q.Append([]byte(`{"b":2}`))
		sink := &fakeSink{}
		if err := Flush(ctx, q, sink, fixedNow); err != nil {
			t.Fatal(err)
		}
		if len(sink.batches) != 1 || sink.batches[0] != `[{"a":1},{"b":2}]` {
			t.Errorf("batches = %v", sink.batches)
		}
		if n, _, _ := q.Stats(); n != 0 || leftClaims(t, q) != 0 {
			t.Errorf("queue still holds %d events or claims", n)
		}
		last, found, err := q.ReadLastFlush()
		traceID := regexp.MustCompile(`^00-([0-9a-f]{32})-`).FindStringSubmatch(sink.traceparents[0])[1]
		want := LastFlush{At: fixedNow(), Sink: "fake", Events: 2, Outcome: "HTTP 202", OK: true, TraceID: traceID}
		if !found || err != nil || last != want {
			t.Errorf("last flush = %+v, %v, %v; want %+v", last, found, err, want)
		}
	})
	t.Run("given a failing sink when flushing then the events go back to the queue", func(t *testing.T) {
		q := newQueue(t)
		q.Append([]byte(`{"a":1}`))
		sink := &fakeSink{err: errors.New("endpoint answered HTTP 503")}
		if err := Flush(ctx, q, sink, fixedNow); err == nil {
			t.Error("Flush() succeeded")
		}
		data, _ := os.ReadFile(q.live())
		last, _, _ := q.ReadLastFlush()
		if string(data) != "{\"a\":1}\n" || leftClaims(t, q) != 0 || last.OK || last.Error != "endpoint answered HTTP 503" {
			t.Errorf("queue %q, last %+v", data, last)
		}
	})
	t.Run("given a torn line when flushing then it is dropped and the rest is sent", func(t *testing.T) {
		q := newQueue(t)
		q.Append([]byte(`{"a":1}`))
		q.Append([]byte(`{"b":`))
		sink := &fakeSink{}
		Flush(ctx, q, sink, fixedNow)
		if len(sink.batches) != 1 || sink.batches[0] != `[{"a":1}]` {
			t.Errorf("batches = %v", sink.batches)
		}
	})
	t.Run("given an empty queue file when flushing then nothing is sent", func(t *testing.T) {
		q := newQueue(t)
		os.MkdirAll(q.Dir, 0o700)
		os.WriteFile(q.live(), []byte("\n"), 0o600)
		sink := &fakeSink{}
		if err := Flush(ctx, q, sink, fixedNow); err != nil || len(sink.batches) != 0 || leftClaims(t, q) != 0 {
			t.Errorf("Flush() = %v, batches %v", err, sink.batches)
		}
		if _, found, _ := q.ReadLastFlush(); found {
			t.Error("an attempt was recorded")
		}
	})
	t.Run("given nothing queued when flushing then nothing happens", func(t *testing.T) {
		sink := &fakeSink{}
		if err := Flush(ctx, newQueue(t), sink, fixedNow); err != nil || len(sink.batches) != 0 {
			t.Errorf("Flush() = %v", err)
		}
	})
	t.Run("given a stale claim and a live queue when flushing then each is a batch with its own trace", func(t *testing.T) {
		q := newQueue(t)
		q.Append([]byte(`{"live":1}`))
		stale := filepath.Join(q.Dir, "telemetry-queue.1.1.sending")
		os.WriteFile(stale, []byte(`{"stale":1}`+"\n"), 0o600)
		sink := &fakeSink{}
		Flush(ctx, q, sink, fixedNow)
		if len(sink.batches) != 2 || sink.traceparents[0] == sink.traceparents[1] {
			t.Errorf("batches %v, traces %v", sink.batches, sink.traceparents)
		}
	})
	t.Run("given an unreadable telemetry directory when flushing then it fails", func(t *testing.T) {
		if err := Flush(ctx, Queue{Dir: fileInTheWay(t)}, &fakeSink{}, fixedNow); err == nil {
			t.Error("Flush() succeeded")
		}
	})
	t.Run("given a claim that cannot be read when delivering then it fails", func(t *testing.T) {
		q := newQueue(t)
		if err := q.deliver(ctx, &fakeSink{}, filepath.Join(q.Dir, "missing.sending"), fixedNow); err == nil {
			t.Error("deliver() succeeded")
		}
	})
}

func TestLastFlush(t *testing.T) {
	t.Run("given no attempt when reading the last flush then none is found", func(t *testing.T) {
		if _, found, err := newQueue(t).ReadLastFlush(); found || err != nil {
			t.Errorf("ReadLastFlush() = %v, %v", found, err)
		}
	})
	t.Run("given a corrupted file when reading the last flush then it fails", func(t *testing.T) {
		q := newQueue(t)
		os.MkdirAll(q.Dir, 0o700)
		os.WriteFile(filepath.Join(q.Dir, lastFlushFile), []byte("{"), 0o600)
		if _, _, err := q.ReadLastFlush(); err == nil {
			t.Error("ReadLastFlush() succeeded")
		}
	})
	t.Run("given a directory in its place when reading the last flush then it fails", func(t *testing.T) {
		q := newQueue(t)
		os.MkdirAll(filepath.Join(q.Dir, lastFlushFile), 0o700)
		if _, _, err := q.ReadLastFlush(); err == nil {
			t.Error("ReadLastFlush() succeeded")
		}
		if err := q.writeLastFlush(LastFlush{}); err == nil {
			t.Error("writeLastFlush() succeeded")
		}
	})
	t.Run("given an unwritable directory when recording the attempt then it fails", func(t *testing.T) {
		if err := (Queue{Dir: fileInTheWay(t)}).writeLastFlush(LastFlush{}); err == nil {
			t.Error("writeLastFlush() succeeded")
		}
	})
	t.Run("given a recorded attempt when reading it then it holds no event content", func(t *testing.T) {
		q := newQueue(t)
		q.Append([]byte(`{"actor":{"email":"jane@example.com"}}`))
		Flush(context.Background(), q, &fakeSink{}, fixedNow)
		data, _ := os.ReadFile(filepath.Join(q.Dir, lastFlushFile))
		var m map[string]any
		if json.Unmarshal(data, &m) != nil || strings.Contains(string(data), "jane") {
			t.Errorf("last-flush.json = %s", data)
		}
	})
}

func leftClaims(t *testing.T, q Queue) int {
	t.Helper()
	entries, _ := os.ReadDir(q.Dir)
	n := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sending") {
			n++
		}
	}
	return n
}
