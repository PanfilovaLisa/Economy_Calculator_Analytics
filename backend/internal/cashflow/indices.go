package cashflow

import (
	"context"
	"sort"
	"sync"
	"time"

	"analytics/internal/indices"
)

type indexPoint struct {
	Date time.Time
	Rate float64
}

type indexSeries struct {
	Points []indexPoint
}

func (s indexSeries) rateAt(t time.Time) (float64, bool) {
	if len(s.Points) == 0 {
		return 0, false
	}
	i := sort.Search(len(s.Points), func(i int) bool {
		return s.Points[i].Date.After(t)
	})
	if i == 0 {
		return 0, false
	}
	return s.Points[i-1].Rate, true
}

// интерфейс получения исторических индексов на дату отчёта
type IndexProvider interface {
	GetIndexSeries(ctx context.Context, indicator string, reportDate time.Time) (indexSeries, error)
}

//связывает пакет internal/indices с интерфейсом IndexProvider
type IndexAdapter struct {
	provider *indices.Provider
}

func NewIndexAdapter() *IndexAdapter {
	return &IndexAdapter{
		provider: indices.NewProvider(),
	}
}

func (a *IndexAdapter) GetIndexSeries(ctx context.Context, indicator string, reportDate time.Time) (indexSeries, error) {
	pts, err := a.provider.GetSeries(ctx, indicator, reportDate)
	if err != nil {
		return indexSeries{}, err
	}
	out := make([]indexPoint, len(pts))
	for i, p := range pts {
		out[i] = indexPoint{Date: p.Date, Rate: p.Rate}
	}
	return indexSeries{Points: out}, nil
}

// PortfolioIndexCache кэширует индексы только на время одного прогона ProcessPortfolio
type PortfolioIndexCache struct {
	base  IndexProvider
	mu    sync.Mutex
	items map[string]*cacheEntry
}

type cacheEntry struct {
	done   chan struct{}
	series indexSeries
	err    error
}

func NewPortfolioIndexCache(base IndexProvider) *PortfolioIndexCache {
	return &PortfolioIndexCache{
		base:  base,
		items: make(map[string]*cacheEntry),
	}
}

func (c *PortfolioIndexCache) GetIndexSeries(ctx context.Context, indicator string, reportDate time.Time) (indexSeries, error) {
	key := indicator + ":" + reportDate.Format("2006-01-02")

	c.mu.Lock()
	entry, exists := c.items[key]
	if !exists {
		entry = &cacheEntry{done: make(chan struct{})}
		c.items[key] = entry
		c.mu.Unlock()

		entry.series, entry.err = c.base.GetIndexSeries(ctx, indicator, reportDate)
		close(entry.done)
		return entry.series, entry.err
	}
	c.mu.Unlock()

	<-entry.done
	return entry.series, entry.err
}
