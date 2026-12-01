package cashflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"analytics/configs"

	"golang.org/x/sync/errgroup"
)

type CurveSet map[string]CurveProvider

type FlowHandler func(deal Deal, flowsByScenario map[string][]CashFlow) error

type CashFlowService struct {
	Config  *configs.Config
	IndexProvider IndexProvider
	Behavior BehaviorModel
	Workers int
}

func NewCashFlowService(conf *configs.Config) *CashFlowService {
	workers := 4
	if conf != nil && conf.Server.Workers > 0 {
		workers = conf.Server.Workers
	}
	return &CashFlowService{
		Config:  conf,
		IndexProvider: NewIndexAdapter(),
		Behavior: NewDefaultConstantBehaviorModel(),
		Workers: workers,
	}
}

func (s *CashFlowService) GenerateCashFlows(
	ctx context.Context,
	deal Deal,
	curve CurveProvider,
	idxProvider IndexProvider,
) ([]CashFlow, error) {
	if idxProvider == nil {
		idxProvider = s.IndexProvider
	}

	dctx, err := prepareContext(ctx, deal, idxProvider, s.Behavior, curve)
	if err != nil {
		return nil, &DealError{DealID: deal.DealID, Err: err}
	}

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

//проверяет зависит ли сделка от сценариев. Зависят если: есть float
func isScenarioDependent(deal Deal) bool {
	if deal.RateType == RateFloat || deal.SubRateTypeCd == RateFloat {
		return true
	}
	// если поменяется реализация prepayment с использованием curve, то нужно добавить сюда
	return false
}

func (s *CashFlowService) ProcessPortfolio(ctx context.Context, file io.Reader, curves CurveSet, onFlows FlowHandler) (Stats, error) {
	var (
		mu    sync.Mutex
		stats Stats
	)

	reqIdxCache := NewPortfolioIndexCache(s.IndexProvider)

	dealsCh := make(chan Deal, s.Workers*2)
	g, gctx := errgroup.WithContext(ctx)

	// Producer
	g.Go(func() error {
		defer close(dealsCh)
		rowErrs, err := StreamDeals(gctx, file, dealsCh, 1000)
		mu.Lock()
		stats.RowErrors = len(rowErrs)
		if len(rowErrs) > 0 {
			stats.FirstRowError = rowErrs[0].Error()
		}
		mu.Unlock()
		return err
	})

	// Workers
	for i := 0; i < s.Workers; i++ {
		g.Go(func() error {
			for d := range dealsCh {
				mu.Lock()
				stats.Loaded++
				mu.Unlock()

				flowsByScenario := make(map[string][]CashFlow, len(curves))

				if len(curves) == 0 {
					flows, err := s.GenerateCashFlows(gctx, d, nil, reqIdxCache)
					if err != nil {
						var de *DealError
						if errors.As(err, &de) {
							mu.Lock()
							stats.DealErrors = append(stats.DealErrors, de)
							mu.Unlock()
							continue
						}
						return err
					}
					flowsByScenario["Baseline"] = flows
				} else if !isScenarioDependent(d) {
					baseCurve := curves["Baseline"]
					flows, err := s.GenerateCashFlows(gctx, d, baseCurve, reqIdxCache)
					if err != nil {
						var de *DealError
						if errors.As(err, &de) {
							mu.Lock()
							stats.DealErrors = append(stats.DealErrors, de)
							mu.Unlock()
							continue
						}
						return err
					}
					for scenName := range curves {
						flowsByScenario[scenName] = flows
					}
				} else {
					var dealErr error
					for scenName, curve := range curves {
						flows, err := s.GenerateCashFlows(gctx, d, curve, reqIdxCache)
						if err != nil {
							dealErr = err
							break
						}
						flowsByScenario[scenName] = flows
					}
					if dealErr != nil {
						var de *DealError
						if errors.As(dealErr, &de) {
							mu.Lock()
							stats.DealErrors = append(stats.DealErrors, de)
							mu.Unlock()
							continue
						}
						return dealErr
					}
				}

				if onFlows != nil {
					if err := onFlows(d, flowsByScenario); err != nil {
						var de *DealError
						if errors.As(err, &de) {
							mu.Lock()
							stats.DealErrors = append(stats.DealErrors, de)
							mu.Unlock()
							continue
						}
						return fmt.Errorf("deal %d handler failed: %w", d.DealID, err)
					}
				}
			}
			return nil
		})
	}

	if err := g.Wait(); err != nil {
		return stats, err
	}

	return stats, nil
}
