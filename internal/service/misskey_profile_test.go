package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMisskeyProfileGuardCachesSuccess(t *testing.T) {
	now := time.Unix(1000, 0)
	guard := newMisskeyProfileGuard()
	guard.now = func() time.Time { return now }
	var calls int32
	fetch := func() (string, error) {
		atomic.AddInt32(&calls, 1)
		return "bio", nil
	}
	if bio, err := guard.get(context.Background(), "u1", fetch); err != nil || bio != "bio" {
		t.Fatalf("first = %q, %v", bio, err)
	}
	if bio, err := guard.get(context.Background(), "u1", fetch); err != nil || bio != "bio" {
		t.Fatalf("cached = %q, %v", bio, err)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("calls = %d, want 1", got)
	}
	now = now.Add(misskeyProfileSuccessTTL)
	if bio, err := guard.get(context.Background(), "u1", fetch); err != nil || bio != "bio" {
		t.Fatalf("after ttl = %q, %v", bio, err)
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("calls after ttl = %d, want 2", got)
	}
}

func TestMisskeyProfileGuardNegativeCacheAndRateLimit(t *testing.T) {
	now := time.Unix(1000, 0)
	guard := newMisskeyProfileGuard()
	guard.now = func() time.Time { return now }
	fetchErr := errors.New("upstream failed")
	var calls int32
	fetch := func() (string, error) {
		atomic.AddInt32(&calls, 1)
		return "", fetchErr
	}
	if _, err := guard.get(context.Background(), "u1", fetch); !errors.Is(err, fetchErr) {
		t.Fatalf("first err = %v", err)
	}
	if _, err := guard.get(context.Background(), "u1", fetch); !errors.Is(err, fetchErr) {
		t.Fatalf("cached err = %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("calls = %d, want 1", got)
	}
	now = now.Add(misskeyProfileFailureTTL + time.Second)
	if _, err := guard.get(context.Background(), "u1", fetch); !errors.Is(err, ErrMisskeyProfileRateLimited) {
		t.Fatalf("rate limited err = %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("calls while rate limited = %d, want 1", got)
	}
	now = now.Add(misskeyProfileMinInterval - misskeyProfileFailureTTL - time.Second)
	if _, err := guard.get(context.Background(), "u1", fetch); !errors.Is(err, fetchErr) {
		t.Fatalf("after interval err = %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("calls after interval = %d, want 2", got)
	}
}

func TestMisskeyProfileGuardSingleflight(t *testing.T) {
	guard := newMisskeyProfileGuard()
	started := make(chan struct{})
	release := make(chan struct{})
	var calls int32
	fetch := func() (string, error) {
		atomic.AddInt32(&calls, 1)
		close(started)
		<-release
		return "shared", nil
	}
	const workers = 8
	type result struct {
		bio string
		err error
	}
	results := make(chan result, workers)
	begin := make(chan struct{})
	for i := 0; i < workers; i++ {
		go func() {
			<-begin
			bio, err := guard.get(context.Background(), "u1", fetch)
			results <- result{bio: bio, err: err}
		}()
	}
	close(begin)
	<-started
	time.Sleep(20 * time.Millisecond)
	close(release)
	for i := 0; i < workers; i++ {
		res := <-results
		if res.err != nil || res.bio != "shared" {
			t.Fatalf("result = %+v", res)
		}
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("calls = %d, want 1", got)
	}
}

func TestMisskeyProfileGuardSeparatesKeysAndBoundsEntries(t *testing.T) {
	guard := newMisskeyProfileGuard()
	guard.maxEntries = 2
	for _, key := range []string{"u1", "u2", "u3", "u4"} {
		key := key
		bio, err := guard.get(context.Background(), key, func() (string, error) {
			return key, nil
		})
		if err != nil || bio != key {
			t.Fatalf("%s = %q, %v", key, bio, err)
		}
	}
	guard.mu.Lock()
	entries := len(guard.entries)
	attempts := len(guard.attempts)
	guard.mu.Unlock()
	if entries > 2 || attempts > 2 {
		t.Fatalf("entries=%d attempts=%d, want <= 2", entries, attempts)
	}
}

func TestMisskeyProfileGuardWaiterCanCancel(t *testing.T) {
	guard := newMisskeyProfileGuard()
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := guard.get(context.Background(), "u1", func() (string, error) {
			close(started)
			<-release
			return "bio", nil
		})
		done <- err
	}()
	<-started
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := guard.get(ctx, "u1", func() (string, error) {
		t.Error("fetch must not be called for waiter")
		return "", nil
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("waiter err = %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("leader err = %v", err)
	}
	guard.mu.Lock()
	entry, ok := guard.entries["u1"]
	guard.mu.Unlock()
	if !ok || entry.bio != "bio" || entry.err != nil {
		t.Fatalf("entry = %+v ok=%v", entry, ok)
	}
}

func TestMisskeyProfileGuardConcurrentSameKey(t *testing.T) {
	guard := newMisskeyProfileGuard()
	var wg sync.WaitGroup
	var calls int32
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			bio, err := guard.get(context.Background(), "same", func() (string, error) {
				atomic.AddInt32(&calls, 1)
				time.Sleep(5 * time.Millisecond)
				return "bio", nil
			})
			if err != nil || bio != "bio" {
				t.Errorf("bio=%q err=%v", bio, err)
			}
		}()
	}
	wg.Wait()
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("calls = %d, want 1", got)
	}
}
