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
	defaultAuthFailureLimit                = 10
	defaultAuthFailureWindow               = 60 * time.Second
	defaultAuthBlockDuration               = 60 * time.Second
	defaultGlobalExternalAuthFailureLimit  = 50
	defaultGlobalExternalAuthFailureWindow = 60 * time.Second
	defaultGlobalExternalAuthBlockDuration = 60 * time.Second
	maxAuthLimiterKeys                     = 4096
)

type authFailBucket struct {
	windowStart  time.Time
	failures     int
	blockedUntil time.Time
	lastSeen     time.Time
}

// authRateLimiter throttles repeated failed WebUI Bearer/ticket authentication attempts
// per remote IP as well as across a global bucket for external (non-loopback) clients.
type authRateLimiter struct {
	mu                          sync.Mutex
	limit                       int
	window                      time.Duration
	blockDuration               time.Duration
	globalExternalLimit         int
	globalExternalWindow        time.Duration
	globalExternalBlockDuration time.Duration
	maxKeys                     int
	buckets                     map[string]*authFailBucket
	globalExternal              *authFailBucket
}

func newAuthRateLimiter() *authRateLimiter {
	return &authRateLimiter{
		limit:                       defaultAuthFailureLimit,
		window:                      defaultAuthFailureWindow,
		blockDuration:               defaultAuthBlockDuration,
		globalExternalLimit:         defaultGlobalExternalAuthFailureLimit,
		globalExternalWindow:        defaultGlobalExternalAuthFailureWindow,
		globalExternalBlockDuration: defaultGlobalExternalAuthBlockDuration,
		maxKeys:                     maxAuthLimiterKeys,
		buckets:                     make(map[string]*authFailBucket),
	}
}

func isLoopbackRemoteAddr(remoteAddr string) bool {
	host := strings.TrimSpace(remoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if zone := strings.IndexByte(host, '%'); zone >= 0 {
		host = host[:zone]
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func parseForwardedIP(raw string) net.IP {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	s = strings.Trim(s, "[]")
	if zone := strings.IndexByte(s, '%'); zone >= 0 {
		s = s[:zone]
	}
	return net.ParseIP(s)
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

// clientKey resolves the rate-limit bucket key for r.
// X-Forwarded-For is honored ONLY when trustProxy is true AND the immediate TCP peer r.RemoteAddr
// is loopback (e.g. a local Nginx/Caddy/Synology/Tailscale reverse proxy). In that case the
// rightmost non-loopback IP in X-Forwarded-For is used so remote clients do not collapse into
// a single "loopback" bucket while resisting client-spoofed leading XFF entries.
func (l *authRateLimiter) clientKey(r *http.Request, trustProxy bool) (key string, isLoopbackIP bool) {
	if r == nil {
		return "unknown", false
	}
	if !trustProxy || !isLoopbackRemoteAddr(r.RemoteAddr) {
		return authRateLimitKey(r.RemoteAddr)
	}
	vals := r.Header.Values("X-Forwarded-For")
	for i := len(vals) - 1; i >= 0; i-- {
		parts := strings.Split(vals[i], ",")
		for j := len(parts) - 1; j >= 0; j-- {
			if ip := parseForwardedIP(parts[j]); ip != nil && !ip.IsLoopback() {
				return authRateLimitKey(ip.String())
			}
		}
	}
	return authRateLimitKey(r.RemoteAddr)
}

func (l *authRateLimiter) isBlocked(key string, isLoopbackIP bool, now time.Time) (time.Duration, bool) {
	if l == nil {
		return 0, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if b, ok := l.buckets[key]; ok {
		b.lastSeen = now
		if now.Before(b.blockedUntil) {
			return b.blockedUntil.Sub(now), true
		}
		if !b.blockedUntil.IsZero() {
			delete(l.buckets, key)
		}
	}
	if !isLoopbackIP && l.globalExternal != nil {
		l.globalExternal.lastSeen = now
		if now.Before(l.globalExternal.blockedUntil) {
			return l.globalExternal.blockedUntil.Sub(now), true
		}
		if !l.globalExternal.blockedUntil.IsZero() {
			l.globalExternal = nil
		}
	}
	return 0, false
}

func (l *authRateLimiter) recordFailure(key string, isLoopbackIP bool, now time.Time) (time.Duration, bool) {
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
	var retryAfter time.Duration
	blocked := false
	if now.Before(b.blockedUntil) {
		retryAfter = b.blockedUntil.Sub(now)
		blocked = true
	} else {
		if !b.blockedUntil.IsZero() || now.Sub(b.windowStart) >= l.window {
			b.windowStart = now
			b.failures = 0
			b.blockedUntil = time.Time{}
		}
		b.failures++
		if b.failures >= l.limit {
			b.blockedUntil = now.Add(l.blockDuration)
			retryAfter = l.blockDuration
			blocked = true
		}
	}

	if !isLoopbackIP && l.globalExternalLimit > 0 {
		gb := l.globalExternal
		if gb == nil {
			gb = &authFailBucket{
				windowStart: now,
				lastSeen:    now,
			}
			l.globalExternal = gb
		}
		gb.lastSeen = now
		if now.Before(gb.blockedUntil) {
			if rem := gb.blockedUntil.Sub(now); rem > retryAfter {
				retryAfter = rem
			}
			blocked = true
		} else {
			if !gb.blockedUntil.IsZero() || now.Sub(gb.windowStart) >= l.globalExternalWindow {
				gb.windowStart = now
				gb.failures = 0
				gb.blockedUntil = time.Time{}
			}
			gb.failures++
			if gb.failures >= l.globalExternalLimit {
				gb.blockedUntil = now.Add(l.globalExternalBlockDuration)
				if l.globalExternalBlockDuration > retryAfter {
					retryAfter = l.globalExternalBlockDuration
				}
				blocked = true
			}
		}
	}
	return retryAfter, blocked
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
	l.globalExternal = nil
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
