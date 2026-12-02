package infra

import "testing"

func TestLimiterForgetsIdlePeople(t *testing.T) {
	l := NewConcurrencyLimiter(4)
	var releases []func()
	for _, who := range []string{"alice", "alice", "bob"} {
		release, ok := l.Acquire(who)
		if !ok {
			t.Fatalf("acquire for %s refused", who)
		}
		releases = append(releases, release)
	}
	if n := l.people(); n != 2 {
		t.Fatalf("%d people tracked, want 2", n)
	}
	for _, release := range releases {
		release()
		release()
	}
	if n := l.people(); n != 0 {
		t.Fatalf("%d people tracked after every release, want 0", n)
	}
}
