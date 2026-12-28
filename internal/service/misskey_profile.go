package service

import (
	"context"
	"errors"
	"sync"
	"time"
)

var (
	ErrMisskeyProfileRateLimited  = errors.New("misskey profile rate limited")
	ErrMisskeyProfileUnauthorized = errors.New("misskey profile unauthorized")
	ErrMisskeyProfileUnavailable  = errors.New("misskey profile unavailable")
)

const (
	misskeyProfileSuccessTTL   = 60 * time.Second
	misskeyProfileFailureTTL   = 20 * time.Second
	misskeyProfileMinInterval  = 30 * time.Second
	misskeyProfileMaxEntries   = 1000
	misskeyProfileFetchTimeout = 10 * time.Second
)

type misskeyProfileEntry struct {
	bio       string
	err       error
	expiresAt time.Time
}

type misskeyProfileFlight struct {
	done chan struct{}
}

type misskeyProfileGuard struct {
	mu          sync.Mutex
	entries     map[string]misskeyProfileEntry
	flights     map[string]*misskeyProfileFlight
	attempts    map[string]time.Time
	successTTL  time.Duration
	failureTTL  time.Duration
	minInterval time.Duration
	maxEntries  int
	now         func() time.Time
}

func newMisskeyProfileGuard() *misskeyProfileGuard {
	return &misskeyProfileGuard{
		entries:     make(map[string]misskeyProfileEntry),
		flights:     make(map[string]*misskeyProfileFlight),
		attempts:    make(map[string]time.Time),
		successTTL:  misskeyProfileSuccessTTL,
		failureTTL:  misskeyProfileFailureTTL,
		minInterval: misskeyProfileMinInterval,
		maxEntries:  misskeyProfileMaxEntries,
		now:         time.Now,
	}
}

func (g *misskeyProfileGuard) prune(now time.Time) {
	for key, entry := range g.entries {
		if !now.Before(entry.expiresAt) {
			delete(g.entries, key)
		}
	}
	for len(g.entries) > g.maxEntries {
		for key := range g.entries {
			delete(g.entries, key)
			break
		}
	}
	for key, at := range g.attempts {
		if now.Sub(at) > g.successTTL {
			delete(g.attempts, key)
		}
	}
	for len(g.attempts) > g.maxEntries {
		for key := range g.attempts {
			delete(g.attempts, key)
			break
		}
	}
}

func (g *misskeyProfileGuard) get(ctx context.Context, key string, fetch func() (string, error)) (string, error) {
	now := g.now()
	g.mu.Lock()
	if entry, ok := g.entries[key]; ok && now.Before(entry.expiresAt) {
		g.mu.Unlock()
		return entry.bio, entry.err
	}
	if flight, ok := g.flights[key]; ok {
		g.mu.Unlock()
		select {
		case <-flight.done:
			g.mu.Lock()
			entry, ok := g.entries[key]
			g.mu.Unlock()
			if ok {
				return entry.bio, entry.err
			}
			return "", ErrMisskeyProfileUnavailable
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	if last, ok := g.attempts[key]; ok && now.Sub(last) < g.minInterval {
		g.mu.Unlock()
		return "", ErrMisskeyProfileRateLimited
	}
	g.attempts[key] = now
	flight := &misskeyProfileFlight{done: make(chan struct{})}
	g.flights[key] = flight
	g.mu.Unlock()

	bio, err := fetch()
	now = g.now()
	ttl := g.successTTL
	if err != nil {
		ttl = g.failureTTL
	}
	g.mu.Lock()
	g.entries[key] = misskeyProfileEntry{bio: bio, err: err, expiresAt: now.Add(ttl)}
	g.prune(now)
	delete(g.flights, key)
	close(flight.done)
	g.mu.Unlock()
	return bio, err
}
