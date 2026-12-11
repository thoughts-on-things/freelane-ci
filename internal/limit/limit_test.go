package limit

import (
	"net/netip"
	"testing"
	"time"
)

func TestAllow(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	l := New(Rate{Burst: 2, Every: 10 * time.Second}, func() time.Time { return now })
	for i := range 2 {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("call %d of the burst refused", i+1)
		}
	}
	if ok, retry := l.Allow("a"); ok || retry != 10*time.Second {
		t.Fatalf("past the burst: %v, retry %v; want refused for 10s", ok, retry)
	}
	if ok, _ := l.Allow("b"); !ok {
		t.Fatal("another key shares a's bucket")
	}
	now = now.Add(4 * time.Second)
	if ok, retry := l.Allow("a"); ok || retry != 6*time.Second {
		t.Fatalf("partly refilled: %v, retry %v; want refused for 6s", ok, retry)
	}
	now = now.Add(6 * time.Second)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("a token refilled but the call was refused")
	}
}

func TestSweepDropsRefilledBuckets(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	l := New(Rate{Burst: 1, Every: time.Second}, func() time.Time { return now })
	l.Allow("once")
	l.Allow("again")
	now = now.Add(sweepEvery)
	l.Allow("again")
	if got := l.size(); got != 1 {
		t.Fatalf("tracking %d keys after a sweep, want only the one in use", got)
	}
}

func TestNilAllowsEverything(t *testing.T) {
	var l *Limiter
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("a nil limiter refused")
	}
}

func TestAddrKey(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.7":               "192.0.2.7",
		"::ffff:192.0.2.7":        "192.0.2.7",
		"2001:db8:1:2:3:4:5:6":    "2001:db8:1:2::/64",
		"2001:db8:1:2:ffff::9999": "2001:db8:1:2::/64",
	} {
		if got := AddrKey(netip.MustParseAddr(in)); got != want {
			t.Errorf("AddrKey(%s) = %s, want %s", in, got, want)
		}
	}
}
