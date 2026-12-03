package telemetry

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newQueue(t *testing.T) Queue {
	t.Helper()
	return Queue{Dir: filepath.Join(t.TempDir(), "telemetry")}
}

func TestDefaultDir(t *testing.T) {
	t.Run("given XDG_CONFIG_HOME when resolving the directory then it is used", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", "/xdg")
		if got, err := DefaultDir(); err != nil || got != filepath.Join("/xdg", "git-commit-sentinel", "telemetry") {
			t.Errorf("DefaultDir() = %q, %v", got, err)
		}
	})
	t.Run("given no XDG_CONFIG_HOME when resolving the directory then it falls back to ~/.config", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", "")
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		if got, err := DefaultDir(); err != nil || got != filepath.Join(home, ".config", "git-commit-sentinel", "telemetry") {
			t.Errorf("DefaultDir() = %q, %v", got, err)
		}
	})
}

func TestInstallationID(t *testing.T) {
	t.Run("given no id when reading it twice then it is created once and kept", func(t *testing.T) {
		q := newQueue(t)
		first, err := q.InstallationID()
		second, err2 := q.InstallationID()
		if err != nil || err2 != nil || first != second || !uuidV7String.MatchString(first) {
			t.Errorf("ids %q %q, errors %v %v", first, second, err, err2)
		}
	})
	t.Run("given a corrupted id file when reading the id then a new one replaces it", func(t *testing.T) {
		q := newQueue(t)
		os.MkdirAll(q.Dir, 0o700)
		os.WriteFile(filepath.Join(q.Dir, installationIDFile), []byte("garbage"), 0o600)
		if id, err := q.InstallationID(); err != nil || !uuidV7String.MatchString(id) {
			t.Errorf("InstallationID() = %q, %v", id, err)
		}
	})
	t.Run("given an unwritable directory when creating the id then it fails", func(t *testing.T) {
		q := Queue{Dir: filepath.Join(fileInTheWay(t), "telemetry")}
		if _, err := q.InstallationID(); err == nil {
			t.Error("InstallationID() succeeded")
		}
	})
}

// fileInTheWay returns a path that is a regular file, so nothing can be created below it.
func fileInTheWay(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "file")
	os.WriteFile(p, nil, 0o600)
	return p
}

func TestAppendAndStats(t *testing.T) {
	t.Run("given an empty queue when appending two events then both are counted", func(t *testing.T) {
		q := newQueue(t)
		for range 2 {
			if ok, err := q.Append([]byte(`{"a":1}`)); !ok || err != nil {
				t.Fatalf("Append() = %v, %v", ok, err)
			}
		}
		if n, size, err := q.Stats(); n != 2 || size != 16 || err != nil {
			t.Errorf("Stats() = %d, %d, %v", n, size, err)
		}
	})
	t.Run("given no queue when reading stats then it is empty", func(t *testing.T) {
		if n, size, err := newQueue(t).Stats(); n != 0 || size != 0 || err != nil {
			t.Errorf("Stats() = %d, %d, %v", n, size, err)
		}
	})
	t.Run("given a full queue when appending then the event is dropped", func(t *testing.T) {
		q := newQueue(t)
		os.MkdirAll(q.Dir, 0o700)
		os.WriteFile(q.live(), bytes.Repeat([]byte("x"), MaxQueueBytes), 0o600)
		if ok, err := q.Append([]byte(`{}`)); ok || err != nil {
			t.Errorf("Append() = %v, %v", ok, err)
		}
	})
	t.Run("given an unwritable directory when appending then it fails", func(t *testing.T) {
		q := Queue{Dir: filepath.Join(fileInTheWay(t), "telemetry")}
		if ok, err := q.Append([]byte(`{}`)); ok || err == nil {
			t.Errorf("Append() = %v, %v", ok, err)
		}
		if _, _, err := q.Stats(); err == nil {
			t.Error("Stats() succeeded")
		}
	})
}

func TestClaim(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	claimAt := func(q Queue, at time.Time, pid int) string {
		p := filepath.Join(q.Dir, fmt.Sprintf("telemetry-queue.%d.%d.sending", at.UnixNano(), pid))
		os.WriteFile(p, []byte("{}\n"), 0o600)
		return p
	}
	t.Run("given a live queue, a stale claim and a fresh claim when claiming then the live and stale ones are taken", func(t *testing.T) {
		q := newQueue(t)
		q.Append([]byte(`{}`))
		stale := claimAt(q, now.Add(-StaleClaimAge-time.Second), 1)
		fresh := claimAt(q, now.Add(-time.Minute), 2)
		os.WriteFile(filepath.Join(q.Dir, "installation-id"), nil, 0o600)
		claimed, err := q.claim(now)
		if err != nil || len(claimed) != 2 {
			t.Fatalf("claim() = %v, %v", claimed, err)
		}
		for _, p := range []string{q.live(), stale} {
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Errorf("%s still there", filepath.Base(p))
			}
		}
		if _, err := os.Stat(fresh); err != nil {
			t.Errorf("fresh claim was taken: %v", err)
		}
		for _, p := range claimed {
			if !claimName.MatchString(filepath.Base(p)) {
				t.Errorf("claim name %s", filepath.Base(p))
			}
		}
	})
	t.Run("given no directory when claiming then nothing is claimed", func(t *testing.T) {
		if claimed, err := newQueue(t).claim(now); err != nil || len(claimed) != 0 {
			t.Errorf("claim() = %v, %v", claimed, err)
		}
	})
	t.Run("given an unreadable directory when claiming then it fails", func(t *testing.T) {
		q := Queue{Dir: fileInTheWay(t)}
		if _, err := q.claim(now); err == nil {
			t.Error("claim() succeeded")
		}
	})
}

func TestRequeue(t *testing.T) {
	t.Run("given a nearly full queue when requeueing then only what fits is kept", func(t *testing.T) {
		q := newQueue(t)
		os.MkdirAll(q.Dir, 0o700)
		os.WriteFile(q.live(), bytes.Repeat([]byte("x"), MaxQueueBytes-10), 0o600)
		if err := q.requeue([][]byte{[]byte(`{"a":1}`), []byte(`{"b":2}`)}); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(q.live())
		if !strings.HasSuffix(string(data), "x{\"a\":1}\n") {
			t.Errorf("queue ends with %q", data[len(data)-12:])
		}
	})
	t.Run("given a missing directory when requeueing then it fails", func(t *testing.T) {
		if err := newQueue(t).requeue([][]byte{[]byte(`{}`)}); err == nil {
			t.Error("requeue() succeeded")
		}
	})
}

func TestRemove(t *testing.T) {
	t.Run("given a telemetry directory when removing then it is gone", func(t *testing.T) {
		q := newQueue(t)
		q.Append([]byte(`{}`))
		if removed, err := q.Remove(); !removed || err != nil {
			t.Errorf("Remove() = %v, %v", removed, err)
		}
		if removed, err := q.Remove(); removed || err != nil {
			t.Errorf("second Remove() = %v, %v", removed, err)
		}
	})
}
