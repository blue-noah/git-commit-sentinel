package telemetry

import (
	"crypto/rand"
	"encoding/hex"
)

// newTraceparent returns a W3C Trace Context traceparent with a fresh
// random trace-id and parent-id (ADR 0006), and the trace-id alone.
func newTraceparent() (traceparent, traceID string) {
	trace := randomNonZero(16)
	parent := randomNonZero(8)
	traceID = hex.EncodeToString(trace)
	return "00-" + traceID + "-" + hex.EncodeToString(parent) + "-01", traceID
}

// randomNonZero returns n random bytes, never all zeros (invalid in traceparent).
func randomNonZero(n int) []byte {
	b := make([]byte, n)
	for {
		rand.Read(b) // never fails since Go 1.24
		for _, c := range b {
			if c != 0 {
				return b
			}
		}
	}
}
