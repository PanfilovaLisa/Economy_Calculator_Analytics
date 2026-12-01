package valuation

import (
	"fmt"
	"time"
)

type Flow interface {
	GetDealID() int
	GetPaymentDate() time.Time
	GetPaymentAmount() float64
	GetReportDate() time.Time
	GetDaysToPayment() int
}

type Engine struct {
	dfCache map[int]float64
}

func NewEngine() *Engine {
	return &Engine{}
}

func CalculatePV[T Flow](e *Engine, flows []T, curve CurveProvider) (float64, error) {
	if len(flows) == 0 {
		return 0, nil
	}

	if e.dfCache == nil {
		e.dfCache = make(map[int]float64)
	}

	var pv float64

	for _, flow := range flows {
		amount := flow.GetPaymentAmount()
		if amount == 0 {
			continue
		}

		days := flow.GetDaysToPayment()
		if days < 0 {
			continue
		}

		df, ok := e.dfCache[days]
		if !ok {
			tenor := float64(days) / 365.0
			var err error
			df, err = curve.GetDiscountFactor(tenor)
			if err != nil {
				return 0, fmt.Errorf("failed to get discount factor: %w", err)
			}
			e.dfCache[days] = df
		}

		if df == 0 {
			continue
		}
		pv += amount * df
	}

	return pv, nil
}