package middleware

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const maxLimiters = 10000

type RateLimiter struct {
	general map[string]*rate.Limiter
	admin   map[string]*rate.Limiter
	asset   map[string]*rate.Limiter
	mu      sync.Mutex
}

func NewRateLimiter() *RateLimiter {
	rl := &RateLimiter{
		general: make(map[string]*rate.Limiter),
		admin:   make(map[string]*rate.Limiter),
		asset:   make(map[string]*rate.Limiter),
	}
	go rl.cleanupLoop()
	return rl
}

func (rl *RateLimiter) getLimiter(key string) *rate.Limiter {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	limiter, exists := rl.general[key]
	if !exists {
		evictLimiters(rl.general)
		limiter = rate.NewLimiter(rate.Limit(10), 50)
		rl.general[key] = limiter
	}
	return limiter
}

func (rl *RateLimiter) getAssetLimiter(key string) *rate.Limiter {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	limiter, exists := rl.asset[key]
	if !exists {
		evictLimiters(rl.asset)
		limiter = rate.NewLimiter(rate.Limit(20), 60)
		rl.asset[key] = limiter
	}
	return limiter
}

func evictLimiters(m map[string]*rate.Limiter) {
	if len(m) < maxLimiters {
		return
	}
	for key, limiter := range m {
		if limiter.Tokens() >= float64(limiter.Burst()) {
			delete(m, key)
		}
	}
	if len(m) >= maxLimiters {
		for key := range m {
			delete(m, key)
			break
		}
	}
}

func (rl *RateLimiter) getAdminLimiter(key string) *rate.Limiter {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	limiter, exists := rl.admin[key]
	if !exists {
		evictLimiters(rl.admin)
		limiter = rate.NewLimiter(rate.Limit(5), 30)
		rl.admin[key] = limiter
	}
	return limiter
}

func (rl *RateLimiter) GeneralLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := GetIPAddress(r)
		var limiter *rate.Limiter
		if isBrandingAssetPath(r.URL.Path) {
			limiter = rl.getAssetLimiter(ip)
		} else {
			limiter = rl.getLimiter(ip)
		}
		if !limiter.Allow() {
			http.Error(w, `{"error":"リクエストが多すぎます。しばらく待ってください"}`, http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isBrandingAssetPath(path string) bool {
	return strings.HasPrefix(path, "/branding/") || path == "/favicon.ico" || path == "/manifest.json"
}

func (rl *RateLimiter) AdminLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := GetIPAddress(r)
		limiter := rl.getAdminLimiter(ip)
		if !limiter.Allow() {
			http.Error(w, `{"error":"リクエストが多すぎます。しばらく待ってください"}`, http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (rl *RateLimiter) cleanupLoop() {
	ticker := time.NewTicker(10 * time.Minute)
	for range ticker.C {
		rl.mu.Lock()
		for key, limiter := range rl.general {
			if limiter.Tokens() >= float64(limiter.Burst()) {
				delete(rl.general, key)
			}
		}
		for key, limiter := range rl.admin {
			if limiter.Tokens() >= float64(limiter.Burst()) {
				delete(rl.admin, key)
			}
		}
		for key, limiter := range rl.asset {
			if limiter.Tokens() >= float64(limiter.Burst()) {
				delete(rl.asset, key)
			}
		}
		rl.mu.Unlock()
	}
}
