package lemonade

import (
	"testing"
	"time"
)

func TestWaitKFD(t *testing.T) {
	// one GPU: no wait, KFD not read
	if !waitKFD(time.Second, time.Millisecond, func() int { return 1 }, func() int { t.Fatal("KFD read"); return 0 }) {
		t.Fatal("one GPU")
	}
	// the second GPU appears on the second look
	n := 0
	if !waitKFD(time.Second, time.Millisecond, func() int { return 2 }, func() int { n++; return min(n, 2) }) || n != 2 {
		t.Fatalf("appears later: looks %d", n)
	}
	// never appears: false after the limit
	t0 := time.Now()
	if waitKFD(30*time.Millisecond, time.Millisecond, func() int { return 2 }, func() int { return 1 }) {
		t.Fatal("missing GPU")
	}
	if d := time.Since(t0); d < 30*time.Millisecond || d > time.Second {
		t.Fatalf("waited %s", d)
	}
}
