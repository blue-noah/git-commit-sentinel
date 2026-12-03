package telemetry

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
	"uuid"
)

// Queue limits (ADR 0005).
const (
	// MaxQueueBytes is the size at which new events are dropped.
	MaxQueueBytes = 1 << 20
	// StaleClaimAge is the age after which a claim left by a crashed flush is retried.
	StaleClaimAge = 10 * time.Minute
)

const (
	queueFile          = "telemetry-queue.ndjson"
	installationIDFile = "installation-id"
	claimSuffix        = ".sending"
)

var (
	claimName    = regexp.MustCompile(`^telemetry-queue\.(\d+)\.\d+\.sending$`)
	uuidV7String = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
)

// Queue is the telemetry directory: the live queue, the claims being
// delivered, the installation id and the outcome of the last flush.
type Queue struct {
	Dir string
}

// DefaultDir is $XDG_CONFIG_HOME/git-commit-sentinel/telemetry, falling
// back to ~/.config, next to the default hooks directory (ADR 0002).
func DefaultDir() (string, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolving home directory: %w", err)
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "git-commit-sentinel", "telemetry"), nil
}

func (q Queue) live() string { return filepath.Join(q.Dir, queueFile) }

// NewEventID returns a lowercase UUIDv7, the event's idempotency key.
func NewEventID() string { return uuid.NewV7().String() }

// InstallationID returns the id of this installation, creating it on first use.
func (q Queue) InstallationID() (string, error) {
	path := filepath.Join(q.Dir, installationIDFile)
	if b, err := os.ReadFile(path); err == nil && uuidV7String.Match(bytes.TrimSpace(b)) {
		return string(bytes.TrimSpace(b)), nil
	}
	if err := os.MkdirAll(q.Dir, 0o700); err != nil {
		return "", err
	}
	id := uuid.NewV7().String()
	if err := os.WriteFile(path, []byte(id+"\n"), 0o600); err != nil {
		return "", err
	}
	return id, nil
}

// Append adds one event to the live queue with a single write. It reports
// false, without error, when the queue is full and the event was dropped.
func (q Queue) Append(line []byte) (bool, error) {
	if info, err := os.Stat(q.live()); err == nil && info.Size() >= MaxQueueBytes {
		return false, nil
	}
	if err := os.MkdirAll(q.Dir, 0o700); err != nil {
		return false, err
	}
	f, err := os.OpenFile(q.live(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return false, err
	}
	_, werr := f.Write(append(append([]byte{}, line...), '\n'))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr == nil, werr
}

// Stats returns the number of queued events and the live queue's size.
func (q Queue) Stats() (events int, size int64, err error) {
	f, err := os.Open(q.live())
	if errors.Is(err, fs.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, 0, err
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), MaxQueueBytes)
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) > 0 {
			events++
		}
	}
	return events, info.Size(), sc.Err()
}

// claim takes the live queue and every stale claim for delivery, by
// renaming each to a unique name; a source already gone was claimed by
// another flush and is skipped.
func (q Queue) claim(now time.Time) ([]string, error) {
	var claimed []string
	if path, err := q.rename(q.live(), now); err == nil {
		claimed = append(claimed, path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	entries, err := os.ReadDir(q.Dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return claimed, err
	}
	for _, e := range entries {
		m := claimName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		nanos, _ := strconv.ParseInt(m[1], 10, 64)
		if now.Sub(time.Unix(0, nanos)) < StaleClaimAge {
			continue
		}
		if path, err := q.rename(filepath.Join(q.Dir, e.Name()), now); err == nil {
			claimed = append(claimed, path)
		}
	}
	return claimed, nil
}

func (q Queue) rename(from string, now time.Time) (string, error) {
	for i := int64(0); ; i++ {
		to := filepath.Join(q.Dir, fmt.Sprintf("telemetry-queue.%d.%d%s", now.UnixNano()+i, os.Getpid(), claimSuffix))
		if _, err := os.Lstat(to); err == nil {
			continue // a name this process already used in the same nanosecond
		}
		return to, os.Rename(from, to)
	}
}

// readClaim returns the claim's events that are valid JSON; a line torn by
// a crash would otherwise fail its batch forever.
func readClaim(path string) ([][]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var lines [][]byte
	for line := range bytes.SplitSeq(data, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) > 0 && json.Valid(line) {
			lines = append(lines, line)
		}
	}
	return lines, nil
}

// requeue appends events back to the live queue while it stays under the cap.
func (q Queue) requeue(lines [][]byte) error {
	f, err := os.OpenFile(q.live(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	size := info.Size()
	var buf bytes.Buffer
	for _, line := range lines {
		if size+int64(buf.Len()+len(line)+1) > MaxQueueBytes {
			break
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	_, err = f.Write(buf.Bytes())
	return err
}

// Remove deletes the telemetry directory and everything in it.
func (q Queue) Remove() (bool, error) {
	if _, err := os.Stat(q.Dir); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return true, os.RemoveAll(q.Dir)
}
