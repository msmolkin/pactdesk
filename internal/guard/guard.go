package guard

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	ErrInputTooLong   = errors.New("input exceeds maximum public length limit")
	ErrRateLimited    = errors.New("rate limit exceeded, retry after 60 seconds")
	ErrBudgetExceeded = errors.New("daily upstream model call cap reached, using deterministic engine")
)

// LoadSecretFile reads a secret value from a file path specified Directly or via an env var ending in _FILE.
// It never logs the path or contents and returns an empty string if unconfigured.
func LoadSecret(directEnv, fileEnv string) string {
	if p := strings.TrimSpace(os.Getenv(fileEnv)); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return strings.TrimSpace(os.Getenv(directEnv))
}

// ValidateInput enforces non-empty text within maxChars and strips null bytes.
func ValidateInput(s string, maxChars int) (string, error) {
	if maxChars <= 0 {
		maxChars = 1500
	}
	clean := strings.ReplaceAll(strings.TrimSpace(s), "\x00", "")
	if len([]rune(clean)) > maxChars {
		return "", ErrInputTooLong
	}
	return clean, nil
}

// CacheKey returns a deterministic SHA-256 hex key over namespace and parts.
func CacheKey(namespace string, parts ...string) string {
	h := sha256.New()
	h.Write([]byte(namespace))
	for _, p := range parts {
		h.Write([]byte{0})
		h.Write([]byte(strings.ToLower(strings.TrimSpace(p))))
	}
	return hex.EncodeToString(h.Sum(nil))
}

type cacheEntry[T any] struct {
	val       T
	expiresAt time.Time
}

// TTLCache is a bounded, concurrency-safe cache so repeated buyer test prompts cost $0 and 0ms.
type TTLCache[T any] struct {
	mu      sync.RWMutex
	maxSize int
	ttl     time.Duration
	items   map[string]cacheEntry[T]
	order   []string
}

func NewTTLCache[T any](maxSize int, ttl time.Duration) *TTLCache[T] {
	if maxSize <= 0 {
		maxSize = 512
	}
	return &TTLCache[T]{
		maxSize: maxSize,
		ttl:     ttl,
		items:   make(map[string]cacheEntry[T], maxSize),
		order:   make([]string, 0, maxSize),
	}
}

func (c *TTLCache[T]) Get(key string) (T, bool) {
	c.mu.RLock()
	ent, ok := c.items[key]
	c.mu.RUnlock()
	var zero T
	if !ok || time.Now().After(ent.expiresAt) {
		return zero, false
	}
	return ent.val, true
}

func (c *TTLCache[T]) Set(key string, val T) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.items[key]; !exists {
		if len(c.order) >= c.maxSize {
			evict := c.order[0]
			c.order = c.order[1:]
			delete(c.items, evict)
		}
		c.order = append(c.order, key)
	}
	c.items[key] = cacheEntry[T]{
		val:       val,
		expiresAt: time.Now().Add(c.ttl),
	}
}

type ipWindow struct {
	count   int
	resetAt time.Time
}

// Limiter enforces per-IP requests per minute and a hard daily upstream LLM call circuit breaker.
type Limiter struct {
	mu           sync.Mutex
	perMin       int
	windows      map[string]ipWindow
	dailyLLMCap  int64
	dailyLLMUsed atomic.Int64
}

func NewLimiter(perMin int, dailyLLMCap int64) *Limiter {
	if perMin <= 0 {
		perMin = 60
	}
	if dailyLLMCap <= 0 {
		dailyLLMCap = 600
	}
	return &Limiter{
		perMin:      perMin,
		windows:     make(map[string]ipWindow),
		dailyLLMCap: dailyLLMCap,
	}
}

func ClientIP(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[0])
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

func (l *Limiter) AllowIP(ip string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	w, ok := l.windows[ip]
	if !ok || now.After(w.resetAt) {
		if len(l.windows) > 4096 {
			for k, v := range l.windows {
				if now.After(v.resetAt) {
					delete(l.windows, k)
				}
			}
		}
		l.windows[ip] = ipWindow{count: 1, resetAt: now.Add(time.Minute)}
		return nil
	}
	if w.count >= l.perMin {
		return ErrRateLimited
	}
	w.count++
	l.windows[ip] = w
	return nil
}

func (l *Limiter) ReserveUpstreamCall() error {
	next := l.dailyLLMUsed.Add(1)
	if next > l.dailyLLMCap {
		l.dailyLLMUsed.Add(-1)
		return ErrBudgetExceeded
	}
	return nil
}

func (l *Limiter) UpstreamUsed() int64 {
	return l.dailyLLMUsed.Load()
}
