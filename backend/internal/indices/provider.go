package indices

import (
	"context"
	"fmt"
	"strings"
	"time"
)

type RateFetcher interface {
	Fetch(ctx context.Context, from, to time.Time) ([]RatePoint, error)
}

type Provider struct {
	fetchers map[string]RateFetcher
}

func NewProvider() *Provider {
	cbrClient := NewClient()
	return &Provider{
		fetchers: map[string]RateFetcher{
			"CBKEY1M": &CBRKeyRateFetcher{client: cbrClient},
		},
	}
}

func (p *Provider) RegisterFetcher(indicator string, f RateFetcher) {
	p.fetchers[normalizeCode(indicator)] = f
}

func (p *Provider) GetSeries(ctx context.Context, indicator string, reportDate time.Time) ([]RatePoint, error) {
	code := normalizeCode(indicator)
	fetcher, exists := p.fetchers[code]
	if !exists {
		return nil, fmt.Errorf("indices: unsupported indicator %q", indicator)
	}
	from := reportDate.AddDate(0, -3, 0)
	return fetcher.Fetch(ctx, from, reportDate)
}

func normalizeCode(s string) string {
	return strings.ToUpper(strings.TrimSpace(s))
}

type CBRKeyRateFetcher struct {
	client *Client
}

func (f *CBRKeyRateFetcher) Fetch(ctx context.Context, from, to time.Time) ([]RatePoint, error) {
	return f.client.FetchKeyRate(ctx, from, to)
}
