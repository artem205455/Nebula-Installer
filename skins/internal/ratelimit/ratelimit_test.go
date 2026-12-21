package ratelimit

import (
	"sync"
	"testing"
	"time"
)

// clock is a test clock a test moves by hand.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock() *clock {
	return &clock{now: time.Date(2026, 11, 24, 18, 0, 0, 0, time.UTC)}
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

var minute = Limit{Name: "public", Count: 3, Window: time.Minute, Message: "3 reads per minute"}

func TestAllowCountsTheWindow(t *testing.T) {
	clock := newClock()
	limiter := New(clock.Now)

	for i := 0; i < 3; i++ {
		if allowed, retry := limiter.Allow("1.2.3.4", minute, 1); !allowed || retry != 0 {
			t.Fatalf("request %d was refused (retry %s)", i+1, retry)
		}
	}
	allowed, retry := limiter.Allow("1.2.3.4", minute, 1)
	if allowed {
		t.Fatal("the fourth request in the window must be refused")
	}
	if retry != time.Minute {
		t.Fatalf("retry = %s, want the rest of the window (%s)", retry, time.Minute)
	}

	// The window is over: the key has its budget again.
	clock.Advance(time.Minute)
	if allowed, _ := limiter.Allow("1.2.3.4", minute, 1); !allowed {
		t.Fatal("a new window must let the key in")
	}
}

func TestTheRetryIsTheRestOfTheWindow(t *testing.T) {
	clock := newClock()
	limiter := New(clock.Now)
	limit := Limit{Name: "public", Count: 1, Window: time.Minute}
	if allowed, _ := limiter.Allow("key", limit, 1); !allowed {
		t.Fatal("the first request must be allowed")
	}
	clock.Advance(20 * time.Second)
	if allowed, retry := limiter.Allow("key", limit, 1); allowed || retry != 40*time.Second {
		t.Fatalf("allowed = %v, retry = %s; want a refusal with 40s", allowed, retry)
	}
}

func TestKeysAndRulesAreSeparate(t *testing.T) {
	limiter := New(nil)
	first := Limit{Name: "public", Count: 1, Window: time.Minute}
	second := Limit{Name: "lookup", Count: 1, Window: time.Minute}

	if allowed, _ := limiter.Allow("1.2.3.4", first, 1); !allowed {
		t.Fatal("the first key must be allowed")
	}
	if allowed, _ := limiter.Allow("1.2.3.4", first, 1); allowed {
		t.Fatal("the same key and rule must be refused")
	}
	if allowed, _ := limiter.Allow("1.2.3.4", second, 1); !allowed {
		t.Fatal("another rule is another window")
	}
	if allowed, _ := limiter.Allow("5.6.7.8", first, 1); !allowed {
		t.Fatal("another key is another window")
	}
}

func TestCostIsSpentAtOnce(t *testing.T) {
	limiter := New(nil)
	limit := Limit{Name: "lookup", Count: 60, Window: time.Minute}
	// A batch of 64 never fits a budget of 60: that is why it has its own
	// rule, and this pins the arithmetic.
	if allowed, _ := limiter.Allow("ip", limit, 64); allowed {
		t.Fatal("64 lookups must not fit a budget of 60")
	}
	if allowed, _ := limiter.Allow("ip", limit, 59); !allowed {
		t.Fatal("59 lookups must fit a budget of 60")
	}
	if allowed, _ := limiter.Allow("ip", limit, 2); allowed {
		t.Fatal("2 more lookups must not fit what is left")
	}
	if allowed, _ := limiter.Allow("ip", limit, 1); !allowed {
		t.Fatal("the last lookup must fit")
	}
}

func TestNilAndOpenRules(t *testing.T) {
	var limiter *Limiter
	if allowed, _ := limiter.Allow("key", minute, 1); !allowed {
		t.Fatal("a nil limiter must allow")
	}
	built := New(nil)
	if allowed, _ := built.Allow("key", Limit{Name: "off", Count: 0, Window: time.Minute}, 1); !allowed {
		t.Fatal("a rule without a budget must allow")
	}
}

func TestTheWindowIsPerKeyUnderConcurrency(t *testing.T) {
	limiter := New(nil)
	limit := Limit{Name: "auth", Count: 10, Window: time.Minute}

	var wait sync.WaitGroup
	var mu sync.Mutex
	allowedCount := 0
	for i := 0; i < 50; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if allowed, _ := limiter.Allow("1.2.3.4", limit, 1); allowed {
				mu.Lock()
				allowedCount++
				mu.Unlock()
			}
		}()
	}
	wait.Wait()
	if allowedCount != 10 {
		t.Fatalf("%d requests were allowed, want exactly 10", allowedCount)
	}
}
