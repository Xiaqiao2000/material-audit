package main

import (
	"crypto/sha256"
	"strings"
	"sync"
	"time"
)

const (
	loginWindow        = 5 * time.Minute
	maxAccountFailures = 8
	maxAddressFailures = 32
)

type loginBucket struct {
	failures []time.Time
	pending  int
}

// Both limits count concurrent attempts before a bind starts. A network or
// directory outage releases the reservation without consuming a failure.
type loginLimiter struct {
	mu        sync.Mutex
	buckets   map[[sha256.Size]byte]*loginBucket
	nextSweep time.Time
}

func (b *loginBucket) expire(now time.Time) {
	for len(b.failures) > 0 && !b.failures[0].After(now.Add(-loginWindow)) {
		b.failures = b.failures[1:]
	}
}

func (b *loginBucket) retryAfter(limit int, now time.Time) time.Duration {
	if b == nil {
		return 0
	}
	b.expire(now)
	if b.pending+len(b.failures) < limit {
		return 0
	}
	if len(b.failures) < limit {
		return time.Second
	}
	return b.failures[0].Add(loginWindow).Sub(now)
}

func (l *loginLimiter) begin(username, ip string) (func(bool), time.Duration) {
	keys := [2][sha256.Size]byte{
		sha256.Sum256([]byte("user:" + strings.ToLower(strings.TrimSpace(username)))),
		sha256.Sum256([]byte("ip:" + ip)),
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.buckets == nil {
		l.buckets = make(map[[sha256.Size]byte]*loginBucket)
	}
	if !now.Before(l.nextSweep) {
		for k, b := range l.buckets {
			b.expire(now)
			if b.pending == 0 && len(b.failures) == 0 {
				delete(l.buckets, k)
			}
		}
		l.nextSweep = now.Add(time.Minute)
	}
	wait := max(l.buckets[keys[0]].retryAfter(maxAccountFailures, now), l.buckets[keys[1]].retryAfter(maxAddressFailures, now))
	if wait > 0 {
		return nil, wait
	}
	for _, k := range keys {
		if l.buckets[k] == nil {
			l.buckets[k] = &loginBucket{}
		}
		l.buckets[k].pending++
	}
	return func(failed bool) {
		l.mu.Lock()
		defer l.mu.Unlock()
		done := time.Now()
		for _, k := range keys {
			b := l.buckets[k]
			b.pending--
			if failed {
				b.failures = append(b.failures, done)
			}
			if b.pending == 0 && len(b.failures) == 0 {
				delete(l.buckets, k)
			}
		}
	}, 0
}
