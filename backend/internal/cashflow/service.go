package cashflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	"analytics/configs"

	"golang.org/x/sync/errgroup"
)

type CurveSet map[string]CurveProvider

type FlowHandler func(deal Deal, flowsByScenario map[string][]CashFlow) error

type CashFlowService struct {
	Config        *configs.Config
	IndexProvider IndexProvider
	Behavior      BehaviorModel
	Workers       int
}

func NewCashFlowService(conf *configs.Config) *CashFlowService {
	workers := 4
	if conf != nil && conf.Server.Workers > 0 {
		workers = conf.Server.Workers
	}
	return &CashFlowService{
		Config:        conf,
		IndexProvider: NewIndexAdapter(),
		Behavior:      NewDefaultConstantBehaviorModel(),
		Workers:       workers,
	}
}

func runDiscriminator(deal Deal, dctx flowContext) ([]CashFlow, error) {
	switch deal.Discriminator {
	case DiscANN:
		return generateAnnFlows(deal, dctx)
	case DiscRGM:
		return generateRGMFlows(deal, dctx)
	case DiscSIMPLE:
		return generateSimpleFlows(deal, dctx)
	default:
		return nil, &DealError{
			DealID: deal.DealID,
			Err:    fmt.Errorf("unknown discriminator %q", deal.Discriminator),
		}
	}
}

type Stats struct {
	Loaded        int
	DealErrors    []*DealError
	RowErrors     int
	FirstRowError string
}

type Result struct {
	Stats
	Cashflows []CashFlow
	TotalPV   float64
}

func isScenarioDependent(deal Deal) bool {
	return deal.RateType == RateFloat || deal.SubRateTypeCd == RateFloat
}

func (s *CashFlowService) ProcessPortfolio(ctx context.Context, file io.Reader, curves CurveSet, onFlows FlowHandler) (Stats, error) {
	var (
		loadedCount atomic.Int64
		mu          sync.Mutex
		stats       Stats
	)

	reqIdxCache := NewPortfolioIndexCache(s.IndexProvider)

	dealsCh := make(chan Deal, s.Workers*16)
	g, gctx := errgroup.WithContext(ctx)

	// Producer
	g.Go(func() error {
		defer close(dealsCh)
		rowErrs, err := StreamDeals(gctx, file, dealsCh, 1000)
		if len(rowErrs) > 0 {
			mu.Lock()
			stats.RowErrors = len(rowErrs)
			stats.FirstRowError = rowErrs[0].Error()
			mu.Unlock()
		}
		return err
	})

	// Workers
	for i := 0; i < s.Workers; i++ {
		g.Go(func() error {
			var localErrors []*DealError

			defer func() {
				if len(localErrors) > 0 {
					mu.Lock()
					stats.DealErrors = append(stats.DealErrors, localErrors...)
					mu.Unlock()
				}
			}()

			for d := range dealsCh {
				loadedCount.Add(1)

				flowsByScenario, err := s.cashflowDealScenarios(gctx, d, curves, reqIdxCache)
				if err != nil {
					var de *DealError
					if errors.As(err, &de) {
						localErrors = append(localErrors, de)
						continue
					}
					return err
				}

				if onFlows != nil {
					if err := onFlows(d, flowsByScenario); err != nil {
						var de *DealError
						if errors.As(err, &de) {
							localErrors = append(localErrors, de)
							continue
						}
						return fmt.Errorf("deal %d handler failed: %w", d.DealID, err)
					}
				}
			}
			return nil
		})
	}

	err := g.Wait()
	stats.Loaded = int(loadedCount.Load())
	return stats, err
}

func (s *CashFlowService) cashflowDealScenarios(
	ctx context.Context,
	d Deal,
	curves CurveSet,
	idxProvider IndexProvider,
) (map[string][]CashFlow, error) {
	baseCtx, err := prepareBaseContext(ctx, d, idxProvider, s.Behavior)
	if err != nil {
		return nil, &DealError{DealID: d.DealID, Err: err}
	}

	if len(curves) == 0 {
		scenCtx, err := applyScenario(baseCtx, d, nil)
		if err != nil {
			return nil, &DealError{DealID: d.DealID, Err: err}
		}
		flows, err := runDiscriminator(d, scenCtx)
		if err != nil {
			return nil, err
		}
		return map[string][]CashFlow{"Baseline": flows}, nil
	}

	if !isScenarioDependent(d) {
		scenName := "Baseline"
		baseCurve := curves[scenName]
		if baseCurve == nil {
			for name, c := range curves {
				scenName = name
				baseCurve = c
				break
			}
		}
		scenCtx, err := applyScenario(baseCtx, d, baseCurve)
		if err != nil {
			return nil, &DealError{DealID: d.DealID, Err: err}
		}
		flows, err := runDiscriminator(d, scenCtx)
		if err != nil {
			return nil, err
		}
		return map[string][]CashFlow{scenName: flows}, nil
	}

	flowsByScenario := make(map[string][]CashFlow, len(curves))
	for scenName, curve := range curves {
		scenCtx, err := applyScenario(baseCtx, d, curve)
		if err != nil {
			return nil, &DealError{DealID: d.DealID, Err: err}
		}
		flows, err := runDiscriminator(d, scenCtx)
		if err != nil {
			return nil, err
		}
		flowsByScenario[scenName] = flows
	}
	return flowsByScenario, nil
}
