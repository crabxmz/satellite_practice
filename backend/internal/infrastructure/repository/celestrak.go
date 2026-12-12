package repository

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

// DefaultCelesTrakURL queries CelesTrak for objects whose name contains
// "STRIX", which returns Synspective's publicly catalogued satellites.
const DefaultCelesTrakURL = "https://celestrak.org/NORAD/elements/gp.php?NAME=STRIX&FORMAT=TLE"

// CelesTrak fetches TLEs over HTTP and caches them.
//
//   - Fresh cache: served from memory.
//   - Stale cache: refreshed. Concurrent callers share one upstream request
//     through singleflight, so a burst of requests cannot flood CelesTrak.
//   - Upstream failure: the last good data is served. If there is none, the
//     fallback repository is used, so the UI keeps working offline.
type CelesTrak struct {
	url      string
	client   *http.Client
	ttl      time.Duration
	fallback usecase.SatelliteRepository
	log      *slog.Logger

	group singleflight.Group
	mu    sync.RWMutex
	cache *Static
	at    time.Time
	// overrides hold injected orbit updates (training). An override is
	// dropped as soon as CelesTrak publishes newer elements for that object.
	overrides map[int]domain.Satellite
	// usingFallback is true while the demo constellation is served because
	// CelesTrak has never been reachable.
	usingFallback bool
	// Failure backoff: after a failed fetch, do not try again until
	// retryAt. Without it every lookup would wait on a dead upstream, and
	// CelesTrak would be hammered while it is down.
	failures int
	retryAt  time.Time
}

const (
	minRetry = time.Minute
	maxRetry = time.Hour
)

var (
	_ usecase.SatelliteRepository = (*CelesTrak)(nil)
	_ usecase.ElementsWriter      = (*CelesTrak)(nil)
)

// NewCelesTrak creates a caching CelesTrak repository. CelesTrak asks
// clients not to poll more than every couple of hours for the same data,
// so keep ttl well above that.
func NewCelesTrak(url string, ttl time.Duration, fallback usecase.SatelliteRepository, log *slog.Logger) *CelesTrak {
	if url == "" {
		url = DefaultCelesTrakURL
	}
	return &CelesTrak{
		url:      url,
		client:   &http.Client{Timeout: 10 * time.Second},
		ttl:      ttl,
		fallback: fallback,
		log:      log,
	}
}

func (c *CelesTrak) List(ctx context.Context) ([]domain.Satellite, error) {
	repo, err := c.current(ctx)
	if err != nil {
		return nil, err
	}
	sats, err := repo.List(ctx)
	for i := range sats {
		sats[i] = c.withOverride(sats[i])
	}
	return sats, err
}

func (c *CelesTrak) Get(ctx context.Context, id int) (domain.Satellite, error) {
	repo, err := c.current(ctx)
	if err != nil {
		return domain.Satellite{}, err
	}
	sat, err := repo.Get(ctx, id)
	return c.withOverride(sat), err
}

// UpdateElements installs injected elements on top of the CelesTrak data.
func (c *CelesTrak) UpdateElements(ctx context.Context, sat domain.Satellite) error {
	if _, err := c.Get(ctx, sat.NoradID); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.overrides == nil {
		c.overrides = map[int]domain.Satellite{}
	}
	c.overrides[sat.NoradID] = sat
	return nil
}

func (c *CelesTrak) withOverride(sat domain.Satellite) domain.Satellite {
	c.mu.RLock()
	o, ok := c.overrides[sat.NoradID]
	c.mu.RUnlock()
	if !ok || sat.Epoch.After(o.Epoch) {
		return sat // newer published elements win
	}
	return o
}

// Source describes where satellite data currently comes from, for the UI.
func (c *CelesTrak) Source() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.usingFallback {
		return "demo (CelesTrak unreachable)"
	}
	return "CelesTrak"
}

func (c *CelesTrak) current(ctx context.Context) (usecase.SatelliteRepository, error) {
	c.mu.RLock()
	cache, at, retryAt := c.cache, c.at, c.retryAt
	c.mu.RUnlock()
	if cache != nil && time.Since(at) < c.ttl {
		return cache, nil
	}
	if time.Now().Before(retryAt) { // recently failed: serve what we have without waiting
		switch {
		case cache != nil:
			return cache, nil
		case c.fallback != nil:
			return c.fallback, nil
		}
	}

	// Detach from the caller's context: the shared fetch must not be
	// cancelled because the first caller went away.
	ch := c.group.DoChan("refresh", func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		return c.fetch(ctx)
	})

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-ch:
		if res.Err == nil {
			fresh := res.Val.(*Static)
			c.mu.Lock()
			c.cache, c.at, c.usingFallback = fresh, time.Now(), false
			c.failures, c.retryAt = 0, time.Time{}
			c.mu.Unlock()
			return fresh, nil
		}
		c.mu.Lock()
		if time.Now().After(c.retryAt) { // count each failed attempt once, not once per waiter
			c.failures++
			c.retryAt = time.Now().Add(min(maxRetry, minRetry<<min(c.failures-1, 6)))
		}
		next := c.retryAt
		c.mu.Unlock()
		if cache != nil {
			c.log.Warn("celestrak refresh failed; serving stale data", "retry_at", next.Format(time.RFC3339), "err", res.Err, "age", time.Since(at).Round(time.Second))
			return cache, nil
		}
		if c.fallback != nil {
			c.mu.Lock()
			c.usingFallback = true
			c.mu.Unlock()
			c.log.Warn("celestrak unavailable; using fallback data", "err", res.Err, "retry_at", next.Format(time.RFC3339))
			return c.fallback, nil
		}
		return nil, res.Err
	}
}

func (c *CelesTrak) fetch(ctx context.Context) (*Static, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "stallite-practice-demo/1.0")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("celestrak: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("celestrak: unexpected status %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 5<<20))
	if err != nil {
		return nil, fmt.Errorf("celestrak: read body: %w", err)
	}
	repo, err := NewStatic(string(body))
	if err != nil {
		return nil, fmt.Errorf("celestrak: %w", err)
	}
	c.log.Info("loaded TLEs from celestrak", "count", len(repo.sats))
	return repo, nil
}
