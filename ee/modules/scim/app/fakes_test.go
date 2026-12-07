// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"encoding/base64"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// fakeHasher "hashes" by reversing and prefixing, enough to tell a value from its hash.
type fakeHasher struct{}

func (fakeHasher) Hex(s string) string {
	r := []rune(s)
	for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
		r[i], r[j] = r[j], r[i]
	}
	return "h:" + string(r)
}
func (fakeHasher) Equal(a, b string) bool { return a == b }

// fakeRandom returns n bytes of a counter, base64url.
type fakeRandom struct {
	n    int
	err  error
	asks []int
}

func (r *fakeRandom) Base64URL(n int) (string, error) {
	r.asks = append(r.asks, n)
	if r.err != nil {
		return "", r.err
	}
	r.n++
	b := []byte(strings.Repeat(strconv.Itoa(r.n%10), n))
	return base64.RawURLEncoding.EncodeToString(b), nil
}

type fakeLimiter struct {
	hits      []string
	allowed   bool
	retry     int
	lockedNow bool
	err       error
}

func (l *fakeLimiter) Hit(_ context.Context, key string) (bool, int, bool, error) {
	l.hits = append(l.hits, key)
	if l.err != nil {
		return false, 0, false, l.err
	}
	return l.allowed, l.retry, l.lockedNow, nil
}

type fakeStore struct {
	rows    map[string]*TokenRecord // by name
	audit   []kernel.AuditEntry
	touched []string
	err     error
	nextID  int
}

func newStore() *fakeStore { return &fakeStore{rows: map[string]*TokenRecord{}} }

func (s *fakeStore) Insert(_ context.Context, name, hash string, audit kernel.AuditFor[TokenRecord]) (*TokenRecord, error) {
	if s.err != nil {
		return nil, s.err
	}
	if _, ok := s.rows[name]; ok {
		return nil, nil
	}
	s.nextID++
	rec := &TokenRecord{ID: "t" + strconv.Itoa(s.nextID), Name: name, Hash: hash, CreatedAt: time.Unix(0, 0)}
	s.rows[name] = rec
	s.audit = append(s.audit, audit(*rec)...)
	c := *rec
	return &c, nil
}

func (s *fakeStore) List(context.Context) ([]TokenRecord, error) {
	if s.err != nil {
		return nil, s.err
	}
	out := []TokenRecord{}
	for _, r := range s.rows {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *fakeStore) Revoke(_ context.Context, name string, at time.Time, audit kernel.AuditFor[TokenRecord]) (*TokenRecord, error) {
	if s.err != nil {
		return nil, s.err
	}
	r, ok := s.rows[name]
	if !ok || r.RevokedAt != nil {
		return nil, nil
	}
	r.RevokedAt = &at
	s.audit = append(s.audit, audit(*r)...)
	c := *r
	return &c, nil
}

func (s *fakeStore) FindByHash(_ context.Context, hash string) (*TokenRecord, error) {
	if s.err != nil {
		return nil, s.err
	}
	for _, r := range s.rows {
		if r.Hash == hash {
			c := *r
			return &c, nil
		}
	}
	return nil, nil
}

var errTouch = errors.New("touch failed")

func (s *fakeStore) Touch(_ context.Context, id string, at time.Time) error {
	if s.err != nil {
		return errTouch
	}
	s.touched = append(s.touched, id)
	for _, r := range s.rows {
		if r.ID == id {
			r.LastUsedAt = &at
		}
	}
	return nil
}

type countingMetrics struct {
	kernel.Metrics
	limiters []string
}

func (m *countingMetrics) LimiterHit(l string) { m.limiters = append(m.limiters, l) }
