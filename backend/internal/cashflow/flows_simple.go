package cashflow

import (
	"time"
	"fmt"
)

// simple: ручной график (principal_payment) или всё в maturity
func generateSimpleFlows(deal Deal, ctx flowContext, buf []CashFlow) ([]CashFlow, error) {
	sched := ctx.schedules
	remaining := ctx.Remaining

	hasAccruedInterest := false

	prevRate := 0.0
	currentRate := ctx.InitialRate
	fromRepricing := time.Time{}
	fromInterest := time.Time{}
	accruedInterestForInterest := 0.0
	fromPrincipal := time.Time{}

	SubPrevRate := 0.0
	subCurrentRate := ctx.SubInitialRate
	fromSubRepricing := time.Time{}
	fromSubInterest := time.Time{}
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
				yearFrac := YearFraction(fromInterest, ev.Date, ctx.DayConvention)
				rate := currentRate
				accruedInterestForInterest += remaining * rate * yearFrac
				fromInterest = ev.Date
			}

			prevRate = currentRate
			currentRate = roundRate(ev.Value)

			if !ctx.SkipRepricingEvents && !fromRepricing.IsZero() && ev.Date.After(ctx.StartDate) {
				cfs = append(cfs, emitRepricing(deal, ctx, fromRepricing, ev.Date, remaining, prevRate, currentRate, subCurrentRate))
			}

			fromRepricing = ev.Date

		case EvInterest:
			if fromInterest.IsZero() && it.j == 1 {
				fromInterest = ev.Date
				if deal.AccruedInterest != nil && *deal.AccruedInterest == 0 && fromInterest.Before(ctx.StartDate) {
					fromInterest = ctx.StartDate
				}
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
				break
			}
			if ev.IsClose {
				principal := remaining
				remaining = 0
				cfs = append(cfs, emitClose(deal, ctx, fromPrincipal, deal.MaturityDate, principal, remaining, currentRate, subCurrentRate))
				return cfs, nil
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

			var principal float64
			principal = roundMoney(ev.Value)
			if principal >= remaining {
				principal = remaining
				remaining = 0
				cfs = append(cfs, emitClose(deal, ctx, sched.Principal[it.i-2].Date, ev.Date, principal, remaining, currentRate, subCurrentRate))
				return cfs, nil
			}

			remaining = roundMoney(remaining - principal)
			cfs = append(cfs, emitPrincipal(deal, ctx, sched.Principal[it.i-2].Date, ev.Date, principal, remaining, currentRate, subCurrentRate))

			fromPrincipal = ev.Date
		}
	}
	return nil, fmt.Errorf("generateAnnFlows: principal schedule not closed")
}
