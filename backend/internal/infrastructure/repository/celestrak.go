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
}

var _ usecase.SatelliteRepository = (*CelesTrak)(nil)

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
	return repo.List(ctx)
}

func (c *CelesTrak) Get(ctx context.Context, id int) (domain.Satellite, error) {
	repo, err := c.current(ctx)
	if err != nil {
		return domain.Satellite{}, err
	}
	return repo.Get(ctx, id)
}

func (c *CelesTrak) current(ctx context.Context) (usecase.SatelliteRepository, error) {
	c.mu.RLock()
	cache, at := c.cache, c.at
	c.mu.RUnlock()
	if cache != nil && time.Since(at) < c.ttl {
		return cache, nil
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
			c.cache, c.at = fresh, time.Now()
			c.mu.Unlock()
			return fresh, nil
		}
		if cache != nil {
			c.log.Warn("celestrak refresh failed; serving stale data", "err", res.Err, "age", time.Since(at).Round(time.Second))
			return cache, nil
		}
		if c.fallback != nil {
			c.log.Warn("celestrak unavailable; using fallback data", "err", res.Err)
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
