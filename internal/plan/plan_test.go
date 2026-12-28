package plan

import (
	"github.com/j2-ms/stacksmith/internal/discovery"
	"testing"
	"time"
)

func TestFreshness(t *testing.T) {
	now := time.Now()
	s := discovery.Snapshot{Host: "spark"}
	r := Request{Action: "adopt"}
	p := New(now, r, s, "v1", Impact{})
	if p.Verify(now, p.ID, p) != nil {
		t.Fatal("valid approval rejected")
	}
	changes := []Plan{New(now, r, s, "v2", Impact{}), New(now, r, discovery.Snapshot{Host: "other"}, "v1", Impact{}), New(now, Request{Action: "join"}, s, "v1", Impact{}), New(now, r, s, "v1", Impact{BackupRequired: true})}
	for _, q := range changes {
		if p.Verify(now, p.ID, q) == nil {
			t.Fatal("drift accepted")
		}
	}
	if p.Verify(p.Expires, p.ID, p) == nil || p.Verify(now.Add(-time.Second), p.ID, p) == nil {
		t.Fatal("accepted stale plan")
	}
	bad := p
	bad.Host = "other"
	if bad.Verify(now, p.ID, p) == nil || bad.Verify(now, p.ID, bad) == nil {
		t.Fatal("tampered plan")
	}
}
