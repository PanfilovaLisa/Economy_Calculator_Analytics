package cashflow

import (
	"fmt"
	"math"
	"time"
)

// аннуитет: фиксированный суммарный платёж,
// тело = PMT − interest, close payment последний платеж
func generateAnnFlows(deal Deal, ctx flowContext, buf []CashFlow) ([]CashFlow, error) {
	sched := ctx.schedules

	if sched.PrincipalPeriod == "ENDDATE" {
		return generateAnnEndDate(deal, ctx, buf)
	}

	n := len(sched.Principal) - 1

	// PMT от текущего остатка, числа платежей и ставки
	remaining := ctx.Remaining
	pmt, err := calcAnnuityPMT(remaining, ctx.InitialRate, n, sched.PrincipalPeriod)
	if err != nil {
		return nil, fmt.Errorf("generateAnnFlows: %w", err)
	}
	pmt = roundMoney(pmt)

	hasAccruedInterest := false

	prevRate := 0.0
	currentRate := ctx.InitialRate
	fromRepricing := time.Time{}
	fromInterest := time.Time{} // начало текущего процентного интервала, может меняться во время репрайсинга и тела
	accruedInterestForInterest := 0.0
	fromPrincipal := time.Time{}      // начало текущего интервала тела, может меняться во время репрайсинга
	accruedInterestOnPrincipal := 0.0 // проценты для формулы тела (с прошлой даты тела)

	SubPrevRate := 0.0
	subCurrentRate := ctx.SubInitialRate
	fromSubRepricing := time.Time{}
	fromSubInterest := time.Time{} //может менятся от sub репрайсинга и тела
	accruedSubInterestForInterest := 0.0

	capNeed := estimateSchedulesCap(sched, deal.BehaviorModelCd, ctx.SkipRepricingEvents)
	var cfs []CashFlow
	if cap(buf) >= capNeed {
		cfs = buf[:0]
	} else {
		cfs = make([]CashFlow, 0, capNeed)
	}

	it := newEventIter(sched, deal.RateType)
	for ev, ok := it.Next(); ok; ev, ok = it.Next() {
		switch ev.Type {
		case EvRepricing:
			if ev.Value == -1 && it.k == 1 {
				fromRepricing = ev.Date
				break
			}
			if !fromInterest.IsZero() && !(hasAccruedInterest && !ev.Date.After(deal.ReportDate)) {
				//копим проценты для процентов со старой ставкой
				yearFrac := YearFraction(fromInterest, ev.Date, ctx.DayConvention)
				rate := currentRate
				accruedInterestForInterest += remaining * rate * yearFrac
				fromInterest = ev.Date
			}
			if !fromPrincipal.IsZero() && !(hasAccruedInterest && !ev.Date.After(deal.ReportDate)) {
				//копим проценты для тела со старой ставкой
				yearFrac := YearFraction(fromPrincipal, ev.Date, ctx.DayConvention)
				rate := currentRate
				accruedInterestOnPrincipal += remaining * rate * yearFrac
				fromPrincipal = ev.Date
			}

			prevRate = currentRate

			// Recast: пересчитать PMT от остатка и оставшихся платежей по новой ставке
			// Оставшиеся платежи - все даты тела после текущей даты события
			currentRate = roundRate(ev.Value)
			remainingPayments := n - (it.i - 1)
			if remainingPayments > 0 {
				pmt, err = calcAnnuityPMT(remaining, currentRate, remainingPayments, sched.PrincipalPeriod)
				if err != nil {
					return nil, fmt.Errorf("generateAnnFlows: %w", err)
				}
				pmt = roundMoney(pmt)
			}

			if !ctx.SkipRepricingEvents && !fromRepricing.IsZero() && !ev.Date.Before(ctx.StartDate) {
				cfs = append(cfs, emitRepricing(deal, ctx, fromRepricing, ev.Date, remaining, prevRate, currentRate, subCurrentRate))
			}

			fromRepricing = ev.Date

		case EvInterest:
			if fromInterest.IsZero() && it.j == 1 {
				fromInterest = ev.Date
				accruedInterestForInterest = 0
				if ctx.AccruedInterest != 0 {
					accruedInterestForInterest = ctx.AccruedInterest
					hasAccruedInterest = true
					fromInterest = deal.ReportDate
				}
				break
			}
			if hasAccruedInterest {
				hasAccruedInterest = false
			}

			yearFrac := YearFraction(fromInterest, ev.Date, ctx.DayConvention)
			rate := currentRate
			accruedInterestForInterest += remaining * rate * yearFrac

			cfs = append(cfs, emitInterest(deal, ctx, sched.Interest[it.j-2].Date, ev.Date, roundMoney(accruedInterestForInterest), remaining, currentRate, subCurrentRate))
			fromInterest = ev.Date
			accruedInterestForInterest = 0

		case SubEvRepricing:
			if ev.Value == -1 && it.n == 1 {
				fromSubRepricing = ev.Date
				break
			}
			if !fromSubInterest.IsZero() {
				yearFrac := YearFraction(fromSubInterest, ev.Date, ctx.DayConvention)
				rate := subCurrentRate
				accruedSubInterestForInterest += remaining * rate * yearFrac
				fromSubInterest = ev.Date
			}

			SubPrevRate = subCurrentRate
			subCurrentRate = roundRate(ev.Value)

			if !ctx.SkipRepricingEvents && !fromSubRepricing.IsZero() && !ev.Date.Before(ctx.StartDate) {
				cfs = append(cfs, emitSubRepricing(deal, ctx, fromSubRepricing, ev.Date, remaining, currentRate, SubPrevRate, subCurrentRate))
			}

			fromSubRepricing = ev.Date

		case SubEvInterest:
			if fromSubInterest.IsZero() && it.m == 1 {
				fromSubInterest = ev.Date
				accruedSubInterestForInterest = 0
				break
			}

			yearFrac := YearFraction(fromSubInterest, ev.Date, ctx.DayConvention)
			rate := subCurrentRate
			accruedSubInterestForInterest += remaining * rate * yearFrac

			cfs = append(cfs, emitSubInterest(deal, ctx, sched.SubInterest[it.m-2].Date, ev.Date, roundMoney(accruedSubInterestForInterest), remaining, currentRate, subCurrentRate))
			fromSubInterest = ev.Date
			accruedSubInterestForInterest = 0

		case EvPrincipal:
			if fromPrincipal.IsZero() && it.i == 1 {
				fromPrincipal = ev.Date
				accruedInterestOnPrincipal = 0
				if ctx.AccruedInterest != 0 {
					accruedInterestOnPrincipal = ctx.AccruedInterest
					hasAccruedInterest = true
					fromPrincipal = deal.ReportDate
				}
				break
			}
			if hasAccruedInterest {
				hasAccruedInterest = false
			}
			if ev.IsClose {
				principal := remaining
				remaining = 0
				cfs = append(cfs, emitClose(deal, ctx, fromPrincipal, deal.MaturityDate, principal, remaining, currentRate, subCurrentRate))
				return cfs, nil
			}

			yearFrac := YearFraction(fromPrincipal, ev.Date, ctx.DayConvention)
			rate := currentRate
			accruedInterestOnPrincipal += remaining * rate * yearFrac

			principal := roundMoney(pmt - roundMoney(accruedInterestOnPrincipal))
			if principal < 0 {
				principal = 0
			}
			if principal > remaining {
				principal = remaining
			}

			if !fromInterest.IsZero() && !fromInterest.Equal(ev.Date) && !(hasAccruedInterest && !ev.Date.After(deal.ReportDate)) {
				yearFrac := YearFraction(fromInterest, ev.Date, ctx.DayConvention)
				rate := currentRate
				accruedInterestForInterest += remaining * rate * yearFrac
				fromInterest = ev.Date
			}
			if !fromSubInterest.IsZero() && !fromSubInterest.Equal(ev.Date) {
				yearFrac := YearFraction(fromSubInterest, ev.Date, ctx.DayConvention)
				rate := subCurrentRate
				accruedSubInterestForInterest += remaining * rate * yearFrac
				fromSubInterest = ev.Date
			}

			remaining = roundMoney(remaining - principal)

			cfs = append(cfs, emitPrincipal(deal, ctx, sched.Principal[it.i-2].Date, ev.Date, principal, remaining, currentRate, subCurrentRate))

			if prep := calcPrepayment(ctx.Behavior, PrepaymentInput{
				Deal:             deal,
				CurrentRate:      currentRate,
				RemainingBalance: remaining,
				FromDate:         fromPrincipal,
				ToDate:           ev.Date,
				DayConvention:    ctx.DayConvention,
				Curve:            ctx.Curve,
			}); prep > 0 {
				if prep >= remaining {
					prep = remaining
					remaining = 0
					cfs = append(cfs, emitPrepayment(deal, ctx, fromPrincipal, ev.Date, prep, remaining, currentRate, subCurrentRate))
					cfs = append(cfs, emitClose(deal, ctx, ev.Date, ev.Date, 0, remaining, currentRate, subCurrentRate))
					return cfs, nil
				}
				remaining = roundMoney(remaining - prep)

				cfs = append(cfs, emitPrepayment(deal, ctx, fromPrincipal, ev.Date, prep, remaining, currentRate, subCurrentRate))

				remainingPayments := len(sched.Principal) - it.i
				if remaining > 0 && remainingPayments > 0 {
					pmt, err = calcAnnuityPMT(remaining, currentRate, remainingPayments, sched.PrincipalPeriod)
					if err != nil {
						return nil, fmt.Errorf("generateAnnFlows: %w", err)
					}
					pmt = roundMoney(pmt)
				}
			}

			fromPrincipal = ev.Date
			accruedInterestOnPrincipal = 0
		}
	}
	return cfs, nil
}

// фиксированный платёж аннуитета
// period нужен, чтобы ставка за период считалась корректно:
// для "1M" r = annualRate/12, для "3M" r = annualRate/4, для "1Y" r = annualRate
func calcAnnuityPMT(principal, annualRate float64, n int, period string) (float64, error) {
	if principal <= 0 {
		return 0, fmt.Errorf("calcAnnuityPMT: principal must be > 0, got %v", principal)
	}
	if annualRate < 0 {
		return 0, fmt.Errorf("calcAnnuityPMT: negative annual rate %v", annualRate)
	}
	if n <= 0 {
		return 0, fmt.Errorf("calcAnnuityPMT: n must be > 0, got %d", n)
	}

	p, err := parsePeriod(period)
	if err != nil {
		return 0, fmt.Errorf("calcAnnuityPMT: %w", err)
	}
	ppy := p.periodsPerYear()

	if annualRate == 0 {
		return principal / float64(n), nil
	}

	if ppy <= 0 {
		return 0, fmt.Errorf("calcAnnuityPMT: unsupported period %q", period)
	}

	r := annualRate / ppy

	denom := 1 - math.Pow(1+r, float64(-n))
	if denom == 0 {
		return 0, fmt.Errorf("calcAnnuityPMT: zero denominator (r=%v, n=%d)", r, n)
	}

	pmt := principal * r / denom
	if math.IsInf(pmt, 0) || math.IsNaN(pmt) {
		return 0, fmt.Errorf("calcAnnuityPMT: non-finite PMT %v (principal=%v, r=%v, n=%d)", pmt, principal, r, n)
	}
	return pmt, nil
}

// ANN без графика тела (PrincipalPeriod == "ENDDATE"):
// тело одним close_payment в maturity, проценты одной суммой в maturity.
// Для deal_id 5 эталон: проценты с deal_dttm (03.11.2020) по 13.01.2023 = 175561.64,
// close_payment 500000 в 13.01.2023.
func generateAnnEndDate(deal Deal, ctx flowContext, buf []CashFlow) ([]CashFlow, error) {
	capNeed := estimateSchedulesCap(ctx.schedules, deal.BehaviorModelCd, ctx.SkipRepricingEvents)
	var cfs []CashFlow
	if cap(buf) >= capNeed {
		cfs = buf[:0]
	} else {
		cfs = make([]CashFlow, 0, capNeed)
	}

	remaining := ctx.Remaining
	currentRate := ctx.InitialRate

	fromInterest := deal.DealDate
	accruedInterest := 0.0
	if ctx.AccruedInterest != 0 {
		accruedInterest = ctx.AccruedInterest
		fromInterest = deal.ReportDate
	}

	yearFrac := YearFraction(fromInterest, deal.MaturityDate, ctx.DayConvention)
	accruedInterest += remaining * currentRate * yearFrac
	cfs = append(cfs, emitInterest(deal, ctx, fromInterest, deal.MaturityDate, roundMoney(accruedInterest), remaining, currentRate, 0))

	principal := remaining
	remaining = 0
	cfs = append(cfs, emitClose(deal, ctx, deal.MaturityDate, deal.MaturityDate, principal, remaining, currentRate, 0))

	return cfs, nil
}