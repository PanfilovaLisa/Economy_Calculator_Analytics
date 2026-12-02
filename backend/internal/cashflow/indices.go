package cashflow

import (
	"context"
	"fmt"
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

// получает историю ставок на заданный интервал [from, to]
type IndexProvider interface {
	GetIndexSeries(ctx context.Context, indicator string, from, to time.Time) (indexSeries, error)
}

// связывает пакет internal/indices с интерфейсом IndexProvider
type IndexAdapter struct {
	provider *indices.Provider
}

func NewIndexAdapter() *IndexAdapter {
	return &IndexAdapter{
		provider: indices.NewProvider(),
	}
}

func (a *IndexAdapter) GetIndexSeries(ctx context.Context, indicator string, from, to time.Time) (indexSeries, error) {
	pts, err := a.provider.GetSeries(ctx, indicator, from, to)
	if err != nil {
		return indexSeries{}, err
	}
	out := make([]indexPoint, len(pts))
	for i, p := range pts {
		out[i] = indexPoint{Date: p.Date, Rate: p.Rate}
	}
	return indexSeries{Points: out}, nil
}

// кэширует индексы на время одного прогона ProcessPortfolio
// и при необходимости докачивает более раннюю историю при встрече длинных сделок
type PortfolioIndexCache struct {
	base  IndexProvider
	mu    sync.Mutex
	items map[string]*cacheEntry
}

type cacheEntry struct {
	done     chan struct{}
	fromDate time.Time
	mu       sync.Mutex
	series   indexSeries
	err      error
}

func NewPortfolioIndexCache(base IndexProvider) *PortfolioIndexCache {
	return &PortfolioIndexCache{
		base:  base,
		items: make(map[string]*cacheEntry),
	}
}

func (c *PortfolioIndexCache) GetIndexSeries(ctx context.Context, indicator string, from, to time.Time) (indexSeries, error) {
	// Базовое окно — 1 год назад от reportDate (to), или раньше, если первая сделка сразу длиннее
	desiredFrom := to.AddDate(-1, 0, 0)
	if from.Before(desiredFrom) {
		desiredFrom = from.AddDate(0, -1, 0)
	}

	key := indicator + ":" + to.Format("2006-01-02")

	c.mu.Lock()
	entry, exists := c.items[key]
	if !exists {
		entry = &cacheEntry{done: make(chan struct{}), fromDate: desiredFrom}
		c.items[key] = entry
		c.mu.Unlock()

		entry.series, entry.err = c.base.GetIndexSeries(ctx, indicator, desiredFrom, to)
		close(entry.done)
	} else {
		c.mu.Unlock()
		<-entry.done
	}

	if entry.err != nil {
		return indexSeries{}, entry.err
	}

	entry.mu.Lock()
	defer entry.mu.Unlock()

	// Если нужная дата левее закэшированного окна - докачиваем недостающий кусок
	if from.Before(entry.fromDate) {
		newFrom := from.AddDate(0, -1, 0)
		fetchTo := entry.fromDate.AddDate(0, 0, -1)

		olderSeries, err := c.base.GetIndexSeries(ctx, indicator, newFrom, fetchTo)
		if err != nil {
			return indexSeries{}, fmt.Errorf("extend index history %s [%s..%s]: %w",
				indicator, newFrom.Format("2006-01-02"), fetchTo.Format("2006-01-02"), err)
		}

		merged := make([]indexPoint, 0, len(olderSeries.Points)+len(entry.series.Points))
		merged = append(merged, olderSeries.Points...)
		merged = append(merged, entry.series.Points...)

		entry.series = indexSeries{Points: merged}
		entry.fromDate = newFrom
	}

	return entry.series, nil
}