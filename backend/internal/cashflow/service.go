package cashflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"analytics/configs"

	"golang.org/x/sync/errgroup"
)

type CurveSet map[string]CurveProvider

type CurveBatch struct {
	Curves          CurveSet
	ScenarioVersion *string
}

type CurveLoader func(ctx context.Context, reportDate time.Time) (CurveBatch, error)

type FlowHandler func(deal Deal, batch CurveBatch, flowsByScenario map[string][]CashFlow) error

var ErrDifferentReportDates = errors.New("different report_dttm in batch")

type CashFlowService struct {
	Config        *configs.Config
	IndexProvider IndexProvider
	Behavior      BehaviorModel
	Workers       int
}

func NewCashFlowService(conf *configs.Config) *CashFlowService {
	workers := runtime.NumCPU()
	if workers < 1 {
		workers = 4
	}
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
	ReportDate    time.Time
	DealErrors    []*DealError
	RowErrors     int
	FirstRowError string
}

func isScenarioDependent(deal Deal) bool {
	return deal.RateType == RateFloat || deal.SubRateTypeCd == RateFloat
}

func (s *CashFlowService) ProcessPortfolio(
	ctx context.Context,
	file io.Reader,
	loadCurves CurveLoader,
	onFlows FlowHandler,
	skipRepricingEvents bool,
) (Stats, error) {
	var (
		loadedCount atomic.Int64
		mu          sync.Mutex
		stats       Stats

		batchMu sync.RWMutex
		batch   CurveBatch
	)

	reqIdxCache := NewPortfolioIndexCache(s.IndexProvider)

	rawCh := make(chan Deal, s.Workers*16)
	dealsCh := make(chan Deal, s.Workers*16)
	g, gctx := errgroup.WithContext(ctx)

	g.Go(func() error {
		defer close(rawCh)
		rowErrs, err := StreamDeals(gctx, file, rawCh, 1000)
		if len(rowErrs) > 0 {
			mu.Lock()
			stats.RowErrors = len(rowErrs)
			stats.FirstRowError = rowErrs[0].Error()
			mu.Unlock()
		}
		return err
	})

	g.Go(func() error {
		defer close(dealsCh)

		var firstReportDate time.Time
		hasFirst := false

		for d := range rawCh {
			if d.ReportDate.IsZero() {
				return fmt.Errorf("deal %d: empty report_dttm", d.DealID)
			}

			if !hasFirst {
				firstReportDate = d.ReportDate
				hasFirst = true

				mu.Lock()
				stats.ReportDate = firstReportDate
				mu.Unlock()

				if loadCurves != nil {
					loadedBatch, err := loadCurves(gctx, firstReportDate)
					if err != nil {
						return err
					}
					batchMu.Lock()
					batch = loadedBatch
					batchMu.Unlock()
				}
			} else if !d.ReportDate.Equal(firstReportDate) {
				return fmt.Errorf("%w: expected %s, got %s in deal %d",
					ErrDifferentReportDates,
					firstReportDate.Format("2006-01-02"),
					d.ReportDate.Format("2006-01-02"),
					d.DealID,
				)
			}

			select {
			case dealsCh <- d:
			case <-gctx.Done():
				return gctx.Err()
			}
		}
		return nil
	})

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

				batchMu.RLock()
				curBatch := batch
				batchMu.RUnlock()

				flowsByScenario, err := s.cashflowDealScenarios(gctx, d, curBatch.Curves, reqIdxCache, skipRepricingEvents)
				if err != nil {
					var de *DealError
					if errors.As(err, &de) {
						localErrors = append(localErrors, de)
						continue
					}
					return err
				}

				if onFlows != nil {
					err := onFlows(d, curBatch, flowsByScenario)
					if err != nil {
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
	skipRepricingEvents bool,
) (map[string][]CashFlow, error) {
	baseCtx, err := prepareBaseContext(ctx, d, idxProvider, s.Behavior)
	if err != nil {
		return nil, &DealError{DealID: d.DealID, Err: err}
	}
	baseCtx.SkipRepricingEvents = skipRepricingEvents

	workSched := baseCtx.schedules
	if hasFutureRepricing(baseCtx.schedules.Repricing) {
		workSched.Repricing = slices.Clone(baseCtx.schedules.Repricing)
	}
	if hasFutureRepricing(baseCtx.schedules.SubRepricing) {
		workSched.SubRepricing = slices.Clone(baseCtx.schedules.SubRepricing)
	}

	if len(curves) == 0 {
		scenCtx, err := applyScenario(baseCtx, workSched, d, nil)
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
		scenCtx, err := applyScenario(baseCtx, workSched, d, baseCurve)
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
		scenCtx, err := applyScenario(baseCtx, workSched, d, curve)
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