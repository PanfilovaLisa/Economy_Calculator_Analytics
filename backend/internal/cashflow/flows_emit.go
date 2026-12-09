package cashflow

import "time"

func GetTimeBucket(days int) string {
	if days <= 1460 {
		if days <= 270 {
			if days <= 30 {
				if days <= 1 {
					return "1d"
				}
				return "1m"
			}
			if days <= 90 {
				return "3m"
			}
			if days <= 180 {
				return "6m"
			}
			return "9m"
		}
		if days <= 547 {
			if days <= 365 {
				return "1y"
			}
			return "1.5y"
		}
		if days <= 730 {
			return "2y"
		}
		if days <= 1095 {
			return "3y"
		}
		return "4y"
	}

	if days <= 3285 {
		if days <= 2190 {
			if days <= 1825 {
				return "5y"
			}
			return "6y"
		}
		if days <= 2555 {
			return "7y"
		}
		if days <= 2920 {
			return "8y"
		}
		return "9y"
	}

	if days <= 5475 {
		if days <= 3650 {
			return "10y"
		}
		return "15y"
	}
	if days <= 7300 {
		return "20y"
	}
	return "30y"
}

func (ctx flowContext) daysFromReport(to time.Time) int {
	return int(to.Unix()/86400) - ctx.ReportDateDays
}

func emitPrincipal(
	deal Deal, ctx flowContext, from, to time.Time, principal, balanceAfter, curRate, subCurRate float64,
) CashFlow {
	days := ctx.daysFromReport(to)
	return CashFlow{
		DealID:          deal.DealID,
		Scenario:        ctx.ScenarioName,
		Currency:        deal.Currency,
		Discriminator:   deal.Discriminator,
		BehaviorModelCd: deal.BehaviorModelCd,
		RateType:        deal.RateType,
		ReportDate:      deal.ReportDate,
		PaymentType:     TypePrincipalPayment,
		DaysToPayment:   days,
		TimeBucket:      GetTimeBucket(days),

		StartDate:        from,
		PaymentDate:      to,
		PrincipalAmount:  ctx.Signed(principal),
		InterestAmount:   0,
		RemainingBalance: ctx.Signed(balanceAfter),

		PrevRate:    curRate,
		CurrentRate: curRate,

		SubRateType:       deal.SubRateTypeCd,
		SubInterestAmount: 0,
		SubPrevRate:       subCurRate,
		SubCurrentRate:    subCurRate,
	}
}

func emitPrepayment(
	deal Deal, ctx flowContext, from, to time.Time, principal, balanceAfter, curRate, subCurRate float64,
) CashFlow {
	cf := emitPrincipal(deal, ctx, from, to, principal, balanceAfter, curRate, subCurRate)
	cf.PaymentType = TypePrepayment
	return cf
}

func emitClose(
	deal Deal, ctx flowContext, from, to time.Time, principal, balanceAfter, curRate, subCurRate float64,
) CashFlow {
	cf := emitPrincipal(deal, ctx, from, to, principal, balanceAfter, curRate, subCurRate)
	cf.PaymentType = TypeClosePayment
	return cf
}

func emitInterest(
	deal Deal, ctx flowContext, from, to time.Time, interest, balanceAfter, curRate, subCurRate float64,
) CashFlow {
	days := ctx.daysFromReport(to)
	return CashFlow{
		DealID:          deal.DealID,
		Scenario:        ctx.ScenarioName,
		Currency:        deal.Currency,
		Discriminator:   deal.Discriminator,
		BehaviorModelCd: deal.BehaviorModelCd,
		RateType:        deal.RateType,
		ReportDate:      deal.ReportDate,
		PaymentType:     TypeInterestPayment,
		DaysToPayment:   days,
		TimeBucket:      GetTimeBucket(days),

		StartDate:        from,
		PaymentDate:      to,
		PrincipalAmount:  0,
		InterestAmount:   ctx.Signed(interest),
		RemainingBalance: ctx.Signed(balanceAfter),

		PrevRate:    curRate,
		CurrentRate: curRate,

		SubRateType:       deal.SubRateTypeCd,
		SubInterestAmount: 0,
		SubPrevRate:       subCurRate,
		SubCurrentRate:    subCurRate,
	}
}

func emitRepricing(
	deal Deal, ctx flowContext, from, to time.Time, balance, prevRate, curRate, subCurRate float64,
) CashFlow {
	days := ctx.daysFromReport(to)
	return CashFlow{
		DealID:          deal.DealID,
		Scenario:        ctx.ScenarioName,
		Currency:        deal.Currency,
		Discriminator:   deal.Discriminator,
		BehaviorModelCd: deal.BehaviorModelCd,
		RateType:        deal.RateType,
		ReportDate:      deal.ReportDate,
		PaymentType:     TypeRepricing,
		DaysToPayment:   days,
		TimeBucket:      GetTimeBucket(days),

		StartDate:        from,
		PaymentDate:      to,
		PrincipalAmount:  0,
		InterestAmount:   0,
		RemainingBalance: ctx.Signed(balance),

		PrevRate:    prevRate,
		CurrentRate: curRate,

		SubRateType:       deal.SubRateTypeCd,
		SubInterestAmount: 0,
		SubPrevRate:       subCurRate,
		SubCurrentRate:    subCurRate,
	}
}

func emitSubInterest(
	deal Deal, ctx flowContext, from, to time.Time, subInterestAmount, balanceAfter, сurRate, subCurRate float64,
) CashFlow {
	days := ctx.daysFromReport(to)
	return CashFlow{
		DealID:          deal.DealID,
		Scenario:        ctx.ScenarioName,
		Currency:        deal.Currency,
		Discriminator:   deal.Discriminator,
		BehaviorModelCd: deal.BehaviorModelCd,
		RateType:        deal.RateType,
		ReportDate:      deal.ReportDate,
		PaymentType:     TypeSubInterestPayment,
		DaysToPayment:   days,
		TimeBucket:      GetTimeBucket(days),

		StartDate:        from,
		PaymentDate:      to,
		PrincipalAmount:  0,
		InterestAmount:   0,
		RemainingBalance: ctx.Signed(balanceAfter),

		PrevRate:    сurRate,
		CurrentRate: сurRate,

		SubRateType:       deal.SubRateTypeCd,
		SubInterestAmount: ctx.Signed(subInterestAmount),
		SubPrevRate:       subCurRate,
		SubCurrentRate:    subCurRate,
	}
}

func emitSubRepricing(
	deal Deal, ctx flowContext, from, to time.Time, balance, сurRate, subPrevRate, subCurRate float64,
) CashFlow {
	days := ctx.daysFromReport(to)
	return CashFlow{
		DealID:          deal.DealID,
		Scenario:        ctx.ScenarioName,
		Currency:        deal.Currency,
		Discriminator:   deal.Discriminator,
		BehaviorModelCd: deal.BehaviorModelCd,
		RateType:        deal.RateType,
		ReportDate:      deal.ReportDate,
		PaymentType:     TypeSubRepricing,
		DaysToPayment:   days,
		TimeBucket:      GetTimeBucket(days),

		StartDate:        from,
		PaymentDate:      to,
		PrincipalAmount:  0,
		InterestAmount:   0,
		RemainingBalance: ctx.Signed(balance),

		PrevRate:    сurRate,
		CurrentRate: сurRate,

		SubRateType:       deal.SubRateTypeCd,
		SubInterestAmount: 0,
		SubPrevRate:       subPrevRate,
		SubCurrentRate:    subCurRate,
	}
}
