package infra

import (
	"sync"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/app"
)

// ConcurrencyLimiter is app.ConcurrencyLimiter in memory: a count of calls in flight per person,
// in this process only. A person with nothing in flight has no entry, so the map holds only the
// people calling right now.
type ConcurrencyLimiter struct {
	perUser  int
	mu       sync.Mutex
	inFlight map[string]int
}

var _ app.ConcurrencyLimiter = (*ConcurrencyLimiter)(nil)

// NewConcurrencyLimiter allows perUser calls in flight per person (perUser >= 1; the composition
// passes no limiter at all for "no cap").
func NewConcurrencyLimiter(perUser int) *ConcurrencyLimiter {
	if perUser < 1 {
		panic("infra.NewConcurrencyLimiter: perUser must be at least 1 (pass no limiter for no cap)")
	}
	return &ConcurrencyLimiter{perUser: perUser, inFlight: map[string]int{}}
}

// Acquire takes one of the person's slots; release gives it back once, however often it is called.
func (l *ConcurrencyLimiter) Acquire(userID string) (release func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.inFlight[userID] >= l.perUser {
		return nil, false
	}
	l.inFlight[userID]++
	var once sync.Once
	return func() { once.Do(func() { l.release(userID) }) }, true
}

func (l *ConcurrencyLimiter) release(userID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n := l.inFlight[userID] - 1; n > 0 {
		l.inFlight[userID] = n
	} else {
		delete(l.inFlight, userID)
	}
}

// Limit is the number of calls in flight allowed per person.
func (l *ConcurrencyLimiter) Limit() int { return l.perUser }

// people is how many people have a call in flight (for tests).
func (l *ConcurrencyLimiter) people() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.inFlight)
}
