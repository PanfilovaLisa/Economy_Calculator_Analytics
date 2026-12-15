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

func runDiscriminator(deal Deal, dctx flowContext, buf []CashFlow) ([]CashFlow, error) {
	switch deal.Discriminator {
	case DiscANN:
		return generateAnnFlows(deal, dctx, buf)
	case DiscRGM:
		return generateRGMFlows(deal, dctx, buf)
	case DiscSIMPLE:
		return generateSimpleFlows(deal, dctx, buf)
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

type workerScratch struct {
	flowsMap  map[string][]CashFlow
	scenBufs  [][]CashFlow
	workRepr  []ScheduleItem
	workSubRp []ScheduleItem
}

func newWorkerScratch() *workerScratch {
	return &workerScratch{
		flowsMap: make(map[string][]CashFlow, 8),
		scenBufs: make([][]CashFlow, 8),
	}
}

func (ws *workerScratch) getBuf(idx int, capHint int) []CashFlow {
	for len(ws.scenBufs) <= idx {
		ws.scenBufs = append(ws.scenBufs, nil)
	}
	b := ws.scenBufs[idx]
	if cap(b) < capHint {
		b = make([]CashFlow, 0, capHint)
	} else {
		b = b[:0]
	}
	return b
}

func (ws *workerScratch) saveBuf(idx int, b []CashFlow) {
	ws.scenBufs[idx] = b[:0]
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
			scratch := newWorkerScratch()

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

				flowsByScenario, err := s.cashflowDealScenarios(gctx, d, curBatch.Curves, reqIdxCache, skipRepricingEvents, scratch)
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
	scratch *workerScratch,
) (map[string][]CashFlow, error) {
	baseCtx, err := prepareBaseContext(ctx, d, idxProvider, s.Behavior)
	if err != nil {
		return nil, &DealError{DealID: d.DealID, Err: err}
	}
	baseCtx.SkipRepricingEvents = skipRepricingEvents

	reuse := skipRepricingEvents && scratch != nil

	workSched := baseCtx.schedules
	if hasFutureRepricing(baseCtx.schedules.Repricing) {
		if reuse {
			if cap(scratch.workRepr) < len(baseCtx.schedules.Repricing) {
				scratch.workRepr = make([]ScheduleItem, len(baseCtx.schedules.Repricing))
			} else {
				scratch.workRepr = scratch.workRepr[:len(baseCtx.schedules.Repricing)]
			}
			copy(scratch.workRepr, baseCtx.schedules.Repricing)
			workSched.Repricing = scratch.workRepr
		} else {
			workSched.Repricing = slices.Clone(baseCtx.schedules.Repricing)
		}
	}
	if hasFutureRepricing(baseCtx.schedules.SubRepricing) {
		if reuse {
			if cap(scratch.workSubRp) < len(baseCtx.schedules.SubRepricing) {
				scratch.workSubRp = make([]ScheduleItem, len(baseCtx.schedules.SubRepricing))
			} else {
				scratch.workSubRp = scratch.workSubRp[:len(baseCtx.schedules.SubRepricing)]
			}
			copy(scratch.workSubRp, baseCtx.schedules.SubRepricing)
			workSched.SubRepricing = scratch.workSubRp
		} else {
			workSched.SubRepricing = slices.Clone(baseCtx.schedules.SubRepricing)
		}
	}

	capHint := estimateSchedulesCap(workSched, d.BehaviorModelCd, skipRepricingEvents)

	if len(curves) == 0 {
		scenCtx, err := applyScenario(baseCtx, workSched, d, nil)
		if err != nil {
			return nil, &DealError{DealID: d.DealID, Err: err}
		}
		var buf []CashFlow
		if reuse {
			buf = scratch.getBuf(0, capHint)
		}
		flows, err := runDiscriminator(d, scenCtx, buf)
		if err != nil {
			var de *DealError
			if errors.As(err, &de) {
				return nil, de
			}
			return nil, &DealError{DealID: d.DealID, Err: err}
		}
		if reuse {
			scratch.saveBuf(0, flows)
			clear(scratch.flowsMap)
			scratch.flowsMap["Baseline"] = flows
			return scratch.flowsMap, nil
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
		var buf []CashFlow
		if reuse {
			buf = scratch.getBuf(0, capHint)
		}
		flows, err := runDiscriminator(d, scenCtx, buf)
		if err != nil {
			var de *DealError
			if errors.As(err, &de) {
				return nil, de
			}
			return nil, &DealError{DealID: d.DealID, Err: err}
		}
		if reuse {
			scratch.saveBuf(0, flows)
			clear(scratch.flowsMap)
			scratch.flowsMap[scenName] = flows
			return scratch.flowsMap, nil
		}
		return map[string][]CashFlow{scenName: flows}, nil
	}

	var flowsByScenario map[string][]CashFlow
	if reuse {
		clear(scratch.flowsMap)
		flowsByScenario = scratch.flowsMap
	} else {
		flowsByScenario = make(map[string][]CashFlow, len(curves))
	}

	idx := 0
	for scenName, curve := range curves {
		scenCtx, err := applyScenario(baseCtx, workSched, d, curve)
		if err != nil {
			return nil, &DealError{DealID: d.DealID, Err: err}
		}
		var buf []CashFlow
		if reuse {
			buf = scratch.getBuf(idx, capHint)
		}
		flows, err := runDiscriminator(d, scenCtx, buf)
		if err != nil {
			var de *DealError
			if errors.As(err, &de) {
				return nil, de
			}
			return nil, &DealError{DealID: d.DealID, Err: err}
		}
		if reuse {
			scratch.saveBuf(idx, flows)
		}
		flowsByScenario[scenName] = flows
		idx++
	}
	return flowsByScenario, nil
}