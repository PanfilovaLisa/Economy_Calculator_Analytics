package cashflow

import (
	"math"
	"fmt"
	"time"
)

type flowContext struct {
	StartDate             time.Time
	Remaining             float64
	InitialRate           float64
	DayConvention         string
	AccruedInterest       float64
	IsDeposit             bool
	RateAt                func(time.Time) float64
	schedules             schedules
	hasSub                bool //true - если есть sub
	SubInitialRate        float64
	Indices               *indexSeries
	SubIndices            *indexSeries
	Behavior              BehaviorModel
	Curve                 ScenarioCurve
} 

func (ctx flowContext) Signed(x float64) float64 {
	if ctx.IsDeposit {
		return -x
	}
	return x
}

func prepareContext(deal Deal, indices map[string]indexSeries, behaviorModel BehaviorModel, curve ScenarioCurve) (flowContext, error) {
	if deal.CurrentPrincipalAmt == 0 {
		return flowContext{}, fmt.Errorf("zero current principal")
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

	//инициализация индекса для сделки
	var rateSeries *indexSeries
	var subRateSeries *indexSeries
	if deal.RateType == RateFloat && deal.BaseIndicator != "" {
		series, ok := indices[deal.BaseIndicator]
		if !ok {
			return flowContext{}, fmt.Errorf("float deal %d: index %q not loaded", deal.DealID, deal.BaseIndicator)
		}
		rateSeries = &series
	}
	if deal.SubRateTypeCd == RateFloat && deal.SubFloatIndicator != "" {
		series, ok := indices[deal.SubFloatIndicator]
		if !ok {
			return flowContext{}, fmt.Errorf("float deal %d: sub index %q not loaded", deal.DealID, deal.SubFloatIndicator)
		}
		subRateSeries = &series
	}

	ctx := flowContext{
		StartDate:             start,
		Remaining:             remaining,
		DayConvention:         conv,
		IsDeposit:             isDeposit,
		Indices:               rateSeries,
		SubIndices:            subRateSeries,
		Behavior:              behaviorModel,
		Curve:                 curve,
	}
	
	accruedInterest := 0.0
	if deal.AccruedInterest != nil && ctx.Signed(*deal.AccruedInterest) > 0 {
		accruedInterest = ctx.Signed(*deal.AccruedInterest)
	}
	ctx.AccruedInterest = accruedInterest

	sched, hasSub, err := buildSchedules(deal, ctx)
	if err != nil {
		return flowContext{}, err
	}

	ctx.schedules = sched
	ctx.hasSub = hasSub

	//начальная ставка
	initialRate := fullRate(deal.InterestRate, deal.BaseIndicatorRate, deal.RateType)
	initialRate = clampRate(initialRate, deal.CapLimitInterestRate, deal.FloorLimitInterestRate)
	switch deal.RateType {
	case RateFloat:
		if len(sched.Repricing) > 0 && sched.Repricing[0].Value != -1 {
			initialRate = sched.Repricing[0].Value
		}
	case RateFixed:
		if len(sched.FixedSteps) > 0 && sched.FixedSteps[0].Value != -1{
			initialRate = sched.FixedSteps[0].Value
		}
	}

	//начальная ставка для sub
	var subInitialRate float64 = 0
	if ctx.hasSub {
		if deal.SubInterestRate != nil {
			subInitialRate = clampRate(*deal.SubInterestRate, deal.SubCapLimitInterestRate, deal.SubFloorLimitInterestRate)
		}
		if deal.SubRateTypeCd == RateFloat{
			if len(sched.SubRepricing) > 0 && sched.SubRepricing[0].Value != -1 {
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