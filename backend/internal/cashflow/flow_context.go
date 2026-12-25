package cashflow

import (
	"context"
	"fmt"
	"math"
	"time"
)

type flowContext struct {
	StartDate                 time.Time
	Remaining                 float64
	InitialRate               float64
	DayConvention             string
	AccruedInterest           float64
	IsDeposit                 bool
	schedules                 Schedules
	hasSub                    bool
	SubInitialRate            float64
	Indices                   *indexSeries
	SubIndices                *indexSeries
	Behavior                  BehaviorModel
	Curve                     CurveProvider
	ScenarioName              string
	IndicatorLag              parsedLag
	SubRepricingFirstEventFlg bool
	SubIndicatorLag           parsedLag
	SkipRepricingEvents       bool
	ReportDateDays            int
}

func (ctx flowContext) Signed(x float64) float64 {
	if ctx.IsDeposit {
		return -x
	}
	return x
}

func prepareBaseContext(
	reqCtx context.Context,
	deal Deal,
	idxProvider IndexProvider,
	behaviorModel BehaviorModel,
) (flowContext, error) {
	if deal.CurrentPrincipalAmt == 0 {
		return flowContext{}, fmt.Errorf("zero current principal")
	}
	if deal.Currency == "" {
		return flowContext{}, fmt.Errorf("empty currency")
	}
	if deal.Currency != "RUB" {
		return flowContext{}, fmt.Errorf("unsupported currency %q: only RUB is supported", deal.Currency)
	}
	if deal.ReportDate.IsZero() {
		return flowContext{}, fmt.Errorf("empty report date")
	}
	if deal.MaturityDate.IsZero() {
		return flowContext{}, fmt.Errorf("empty maturity date")
	}
	if deal.DealDate.IsZero() {
		return flowContext{}, fmt.Errorf("empty deal date")
	}
	if !deal.ReportDate.Before(deal.MaturityDate) {
		return flowContext{}, fmt.Errorf("report date %s >= maturity %s",
			deal.ReportDate.Format("2006-01-02"),
			deal.MaturityDate.Format("2006-01-02"))
	}

	isDeposit := deal.CurrentPrincipalAmt < 0
	remaining := math.Abs(deal.CurrentPrincipalAmt)

	start := deal.ReportDate
	if deal.DealDate.After(start) {
		start = deal.DealDate
	}
	if !start.Before(deal.MaturityDate) {
		return flowContext{}, fmt.Errorf("start date %s >= maturity %s",
			start.Format("2006-01-02"),
			deal.MaturityDate.Format("2006-01-02"))
	}
	conv := normalizeDayConvention(deal.DayConvention)

	lag, err := parseLag(deal.IndicatorLagCd)
	if err != nil {
		return flowContext{}, err
	}

	subLag, err := parseLag(deal.SubIndicatorLagCd)
	if err != nil {
		return flowContext{}, err
	}

	subRepricingFirstEventFlg := false
	if deal.SubRepricingFirstEventFlg != nil {
		if *deal.SubRepricingFirstEventFlg == 1 {
			subRepricingFirstEventFlg = true
		} else if *deal.SubRepricingFirstEventFlg != 0 {
			return flowContext{}, fmt.Errorf("unknown SubRepricingFirstEventFlg")
		}
	}

	var rateSeries *indexSeries
	var subRateSeries *indexSeries
	if deal.RateType == RateFloat && deal.BaseIndicator != "" {
		if idxProvider == nil {
			return flowContext{}, fmt.Errorf("float deal %d: index provider is nil", deal.DealID)
		}
		histFrom := deal.DealDate
		if lag.IsNegative {
			histFrom = lag.Apply(histFrom)
		}
		series, err := idxProvider.GetIndexSeries(reqCtx, deal.BaseIndicator, histFrom, deal.ReportDate)
		if err != nil {
			return flowContext{}, fmt.Errorf("float deal %d: load index %q: %w", deal.DealID, deal.BaseIndicator, err)
		}
		rateSeries = &series
	}
	if deal.SubRateTypeCd == RateFloat && deal.SubFloatIndicator != "" {
		if idxProvider == nil {
			return flowContext{}, fmt.Errorf("float deal %d: index provider is nil", deal.DealID)
		}
		histFrom := deal.DealDate
		if subLag.IsNegative {
			histFrom = subLag.Apply(histFrom)
		}
		series, err := idxProvider.GetIndexSeries(reqCtx, deal.SubFloatIndicator, histFrom, deal.ReportDate)
		if err != nil {
			return flowContext{}, fmt.Errorf("float deal %d: load sub index %q: %w", deal.DealID, deal.SubFloatIndicator, err)
		}
		subRateSeries = &series
	}

	ctx := flowContext{
		StartDate:                 start,
		Remaining:                 remaining,
		DayConvention:             conv,
		IsDeposit:                 isDeposit,
		Indices:                   rateSeries,
		SubIndices:                subRateSeries,
		Behavior:                  behaviorModel,
		IndicatorLag:              lag,
		SubRepricingFirstEventFlg: subRepricingFirstEventFlg,
		SubIndicatorLag:           subLag,
		ReportDateDays:            int(deal.ReportDate.Unix() / 86400),
	}

	accruedInterest := 0.0
	if deal.AccruedInterest != nil && ctx.Signed(*deal.AccruedInterest) > 0 {
		accruedInterest = ctx.Signed(*deal.AccruedInterest)
	}
	ctx.AccruedInterest = accruedInterest

	sched, hasSub, err := buildBaseSchedules(deal, ctx)
	if err != nil {
		return flowContext{}, err
	}

	ctx.schedules = sched
	ctx.hasSub = hasSub
	return ctx, nil
}

func applyScenario(baseCtx flowContext, workSched Schedules, deal Deal, curve CurveProvider) (flowContext, error) {
	ctx := baseCtx
	ctx.Curve = curve
	if curve != nil {
		ctx.ScenarioName = curve.GetScenarioName()
	} else {
		ctx.ScenarioName = "Baseline"
	}

	sched, err := applyScenarioRepricing(deal, ctx, baseCtx.schedules, workSched)
	if err != nil {
		return flowContext{}, err
	}
	ctx.schedules = sched

	var initialRate float64
	hasCurrentPeriodRate := (deal.CurrentPeriodInterestRate != nil && deal.CurrentPeriodBaseIndicatorRate != nil) ||
		(deal.CurrentPeriodInterestRate != nil && *deal.CurrentPeriodInterestRate != 0) ||
		(deal.CurrentPeriodBaseIndicatorRate != nil && *deal.CurrentPeriodBaseIndicatorRate != 0)

	if hasCurrentPeriodRate {
		var curMargin, curBase float64
		if deal.CurrentPeriodInterestRate != nil {
			curMargin = *deal.CurrentPeriodInterestRate
		}
		if deal.CurrentPeriodBaseIndicatorRate != nil {
			curBase = *deal.CurrentPeriodBaseIndicatorRate
		}
		initialRate = curMargin + curBase
		initialRate = clampRate(initialRate, deal.CapLimitInterestRate, deal.FloorLimitInterestRate)
	} else {
		initialRate = fullRate(deal.InterestRate, deal.BaseIndicatorRate, deal.RateType)
		initialRate = clampRate(initialRate, deal.CapLimitInterestRate, deal.FloorLimitInterestRate)
		switch deal.RateType {
		case RateFloat:
			if len(sched.Repricing) > 0 && sched.Repricing[0].Value != -1 && !sched.Repricing[0].Date.After(ctx.StartDate) {
				initialRate = sched.Repricing[0].Value
			} else if deal.BaseIndicatorRate == nil && ctx.Indices != nil {
				if v, ok := ctx.Indices.rateAt(deal.ReportDate); ok {
					initialRate = clampRate(deal.InterestRate+v, deal.CapLimitInterestRate, deal.FloorLimitInterestRate)
				}
			}
		case RateFixed:
			if len(sched.FixedSteps) > 0 && sched.FixedSteps[0].Value != -1 && !sched.FixedSteps[0].Date.After(ctx.StartDate) {
				initialRate = sched.FixedSteps[0].Value
			}
		}
	}

	var subInitialRate float64
	if ctx.hasSub {
		if deal.SubInterestRate != nil {
			subInitialRate = clampRate(*deal.SubInterestRate, deal.SubCapLimitInterestRate, deal.SubFloorLimitInterestRate)
		}
		if deal.SubRateTypeCd == RateFloat {
			if len(sched.SubRepricing) > 0 && sched.SubRepricing[0].Value != -1 && !sched.SubRepricing[0].Date.After(ctx.StartDate) {
				subInitialRate = sched.SubRepricing[0].Value
			}
		}
	}

	ctx.InitialRate = roundRate(initialRate)
	ctx.SubInitialRate = roundRate(subInitialRate)

	return ctx, nil
}

func normalizeDayConvention(s string) string {
	switch s {
	case "ACT/365", "ACT/ACT", "ACT/ACT ISDA":
		return s
	default:
		return "ACT/365"
	}
}
