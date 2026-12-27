package ratelimit

import (
	"sync"
	"time"
)

// TokenBucket implements the token bucket algorithm for rate limiting.
// Tokens refill at a steady rate up to a maximum capacity.
// Each request consumes 1 token; if no tokens remain, the request is throttled.
type TokenBucket struct {
	capacity   float64
	tokens     float64
	refillRate float64 // tokens per second
	lastRefill time.Time
	mu         sync.Mutex
}

func NewTokenBucket(capacity, refillRate float64) *TokenBucket {
	return &TokenBucket{
		capacity:   capacity,
		tokens:     capacity,
		refillRate: refillRate,
		lastRefill: time.Now(),
	}
}

// Allow reports whether a single token can be consumed.
func (tb *TokenBucket) Allow() bool {
	tb.mu.Lock()
	defer tb.mu.Unlock()

	now := time.Now()
	elapsed := now.Sub(tb.lastRefill).Seconds()
	tb.tokens = tb.tokens + elapsed*tb.refillRate
	if tb.tokens > tb.capacity {
		tb.tokens = tb.capacity
	}
	tb.lastRefill = now

	if tb.tokens >= 1.0 {
		tb.tokens -= 1.0
		return true
	}
	return false
}

const (
	maxLimiterBuckets = 20000
	bucketStaleAfter  = 10 * time.Minute
)

// IPTokenBucketLimiter manages per-IP rate limiters in memory with bounded size & lazy eviction.
type IPTokenBucketLimiter struct {
	capacity   float64
	refillRate float64
	buckets    sync.Map
	count      int64
	lastSweep  sync.Mutex
	sweptAt    time.Time
}

func NewIPLimiter(capacity, refillRate float64) *IPTokenBucketLimiter {
	return &IPTokenBucketLimiter{
		capacity:   capacity,
		refillRate: refillRate,
		sweptAt:    time.Now(),
	}
}

func (l *IPTokenBucketLimiter) maybeSweep() {
	l.lastSweep.Lock()
	defer l.lastSweep.Unlock()
	if time.Since(l.sweptAt) < time.Minute && l.count < maxLimiterBuckets {
		return
	}
	l.sweptAt = time.Now()
	now := time.Now()
	var n int64
	l.buckets.Range(func(k, v any) bool {
		tb := v.(*TokenBucket)
		tb.mu.Lock()
		stale := now.Sub(tb.lastRefill) > bucketStaleAfter
		tb.mu.Unlock()
		if stale || n >= maxLimiterBuckets {
			l.buckets.Delete(k)
			return true
		}
		n++
		return true
	})
	l.count = n
}

// Allow checks if the given IP address is allowed to proceed.
func (l *IPTokenBucketLimiter) Allow(ip string) bool {
	if ip == "" {
		return true
	}
	l.maybeSweep()
	val, ok := l.buckets.Load(ip)
	if !ok {
		actual, loaded := l.buckets.LoadOrStore(ip, NewTokenBucket(l.capacity, l.refillRate))
		val = actual
		if !loaded {
			l.count++
		}
	}
	bucket := val.(*TokenBucket)
	return bucket.Allow()
}

