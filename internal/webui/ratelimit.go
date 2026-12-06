package webui

import (
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultAuthFailureLimit  = 10
	defaultAuthFailureWindow = 60 * time.Second
	defaultAuthBlockDuration = 60 * time.Second
	maxAuthLimiterKeys       = 4096
)

type authFailBucket struct {
	windowStart  time.Time
	failures     int
	blockedUntil time.Time
	lastSeen     time.Time
}

// authRateLimiter throttles repeated failed WebUI Bearer/ticket authentication attempts per remote IP.
type authRateLimiter struct {
	mu            sync.Mutex
	limit         int
	window        time.Duration
	blockDuration time.Duration
	maxKeys       int
	buckets       map[string]*authFailBucket
}

func newAuthRateLimiter() *authRateLimiter {
	return &authRateLimiter{
		limit:         defaultAuthFailureLimit,
		window:        defaultAuthFailureWindow,
		blockDuration: defaultAuthBlockDuration,
		maxKeys:       maxAuthLimiterKeys,
		buckets:       make(map[string]*authFailBucket),
	}
}

func authRateLimitKey(remoteAddr string) (key string, isLoopbackIP bool) {
	host := strings.TrimSpace(remoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if zone := strings.IndexByte(host, '%'); zone >= 0 {
		host = host[:zone]
	}
	ip := net.ParseIP(host)
	if ip == nil {
		if host == "" {
			return "unknown", false
		}
		return strings.ToLower(host), strings.EqualFold(host, "localhost")
	}
	if ip.IsLoopback() {
		return "loopback", true
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String(), false
	}
	// Normalize external IPv6 clients to their /64 prefix to resist interface-ID rotation bypasses.
	prefix := ip.Mask(net.CIDRMask(64, 128))
	return prefix.String() + "/64", false
}

func (l *authRateLimiter) isBlocked(key string, now time.Time) (time.Duration, bool) {
	if l == nil {
		return 0, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		return 0, false
	}
	b.lastSeen = now
	if now.Before(b.blockedUntil) {
		return b.blockedUntil.Sub(now), true
	}
	if !b.blockedUntil.IsZero() {
		delete(l.buckets, key)
	}
	return 0, false
}

func (l *authRateLimiter) recordFailure(key string, now time.Time) (time.Duration, bool) {
	if l == nil {
		return 0, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		l.pruneOrEvictLocked(now)
		b = &authFailBucket{
			windowStart: now,
			lastSeen:    now,
		}
		l.buckets[key] = b
	}
	b.lastSeen = now
	if now.Before(b.blockedUntil) {
		return b.blockedUntil.Sub(now), true
	}
	if !b.blockedUntil.IsZero() || now.Sub(b.windowStart) >= l.window {
		b.windowStart = now
		b.failures = 0
		b.blockedUntil = time.Time{}
	}
	b.failures++
	if b.failures >= l.limit {
		b.blockedUntil = now.Add(l.blockDuration)
		return l.blockDuration, true
	}
	return 0, false
}

func (l *authRateLimiter) recordSuccess(key string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	delete(l.buckets, key)
	l.mu.Unlock()
}

func (l *authRateLimiter) reset() {
	if l == nil {
		return
	}
	l.mu.Lock()
	clear(l.buckets)
	l.mu.Unlock()
}

func (l *authRateLimiter) pruneOrEvictLocked(now time.Time) {
	if len(l.buckets) < l.maxKeys {
		return
	}
	for k, b := range l.buckets {
		if (b.blockedUntil.IsZero() || !now.Before(b.blockedUntil)) && now.Sub(b.windowStart) >= l.window {
			delete(l.buckets, k)
		}
	}
	if len(l.buckets) < l.maxKeys {
		return
	}
	var oldestKey string
	var oldestTime time.Time
	for k, b := range l.buckets {
		if oldestKey == "" || b.lastSeen.Before(oldestTime) {
			oldestKey = k
			oldestTime = b.lastSeen
		}
	}
	if oldestKey != "" {
		delete(l.buckets, oldestKey)
	}
}

func writeRateLimited(w http.ResponseWriter, retryAfter time.Duration) {
	secs := int(retryAfter.Round(time.Second).Seconds())
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeJSONError(w, http.StatusTooManyRequests, "RATE_LIMITED", "too many failed WebUI authentication attempts; retry later")
}
