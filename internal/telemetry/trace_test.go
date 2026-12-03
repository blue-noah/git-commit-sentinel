package telemetry

import (
	"regexp"
	"testing"
)

func TestNewTraceparent(t *testing.T) {
	t.Run("given two attempts when generating trace contexts then each is valid and fresh", func(t *testing.T) {
		valid := regexp.MustCompile(`^00-([0-9a-f]{32})-[0-9a-f]{16}-01$`)
		tp1, id1 := newTraceparent()
		tp2, id2 := newTraceparent()
		m := valid.FindStringSubmatch(tp1)
		if m == nil || m[1] != id1 || !valid.MatchString(tp2) || id1 == id2 {
			t.Errorf("traceparents %q (%s), %q (%s)", tp1, id1, tp2, id2)
		}
	})
}
