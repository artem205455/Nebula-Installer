// Package ratelimit is the API's limiter: one fixed window per key and per
// rule, with the numbers of docs/CONTRACT-SKINS.md §5.
//
// It is per process on purpose: the service is one process behind its reverse
// proxy, so one window is one window. A restart clears the windows, and that is
// stated in the README rather than hidden behind a shared store this service
// does not have.
package ratelimit

import (
	"fmt"
	"sync"
	"time"
)

// Limit is one rule: how much one key may spend in one window.
type Limit struct {
	// Name tells the rules of one key apart: two rules with one key are two
	// windows.
	Name string
	// Count is the budget of the window.
	Count int
	// Window is the length of the window.
	Window time.Duration
	// Message is the sentence a 429 carries, and is built from Count and
	// Window when it is empty.
	Message string
}

// Describe is the sentence a refusal carries.
func (l Limit) Describe() string {
	if l.Message != "" {
		return l.Message
	}
	return fmt.Sprintf("%d requests per %s", l.Count, l.Window.String())
}

// bucket is one key's window.
type bucket struct {
	start  time.Time
	window time.Duration
	used   int
}

// Limiter holds the windows of every key.
type Limiter struct {
	mu      sync.Mutex
	now     func() time.Time
	buckets map[string]*bucket
	calls   int
}

// New builds a limiter. A nil clock is the real one, and a fake one is what a
// test uses.
func New(now func() time.Time) *Limiter {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &Limiter{now: now, buckets: map[string]*bucket{}}
}

// Allow spends cost against one rule and one key. It answers whether the
// request may proceed and, when it may not, how long the key has to wait: the
// rest of the current window.
func (l *Limiter) Allow(key string, limit Limit, cost int) (bool, time.Duration) {
	if l == nil || limit.Count <= 0 || limit.Window <= 0 {
		return true, 0
	}
	if cost < 1 {
		cost = 1
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	l.calls++
	if l.calls%1024 == 0 {
		l.sweep(now)
	}

	name := limit.Name + "|" + key
	current, found := l.buckets[name]
	if !found || !now.Before(current.start.Add(current.window)) {
		current = &bucket{start: now, window: limit.Window}
		l.buckets[name] = current
	}
	if current.used+cost > limit.Count {
		wait := current.start.Add(current.window).Sub(now)
		if wait < 0 {
			wait = 0
		}
		return false, wait
	}
	current.used += cost
	return true, 0
}

// sweep drops the windows that are over, so a limiter that sees many addresses
// does not remember them forever.
func (l *Limiter) sweep(now time.Time) {
	for name, current := range l.buckets {
		if !now.Before(current.start.Add(current.window)) {
			delete(l.buckets, name)
		}
	}
}
