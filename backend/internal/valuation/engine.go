package valuation

import (
	"fmt"
	"time"
)

// Flow — интерфейс, которому должен соответствовать поток.
type Flow interface {
	GetDealID() int
	GetPaymentDate() time.Time
	GetPaymentAmount() float64
	GetReportDate() time.Time
	GetDaysToPayment() int // <-- Добавлен для оптимизации
}

// Engine — движок для расчета PV и метрик.
type Engine struct {
	dfCache map[int]float64
}

// NewEngine создает движок. Кэш будет инициализирован лениво.
func NewEngine() *Engine {
	return &Engine{}
}

type PortfolioResult struct {
	TotalPV    float64
	DealsCount int
	DealPVs    map[int]float64
}

// CalculatePV вычисляет PV для набора потоков одной сделки.
// Использует дженерики, чтобы принимать []cashflow.CashFlow без конвертации.
func CalculatePV[T Flow](e *Engine, flows []T, curve CurveProvider) (float64, error) {
	if len(flows) == 0 {
		return 0, nil
	}

	// Ленивая инициализация кэша
	if e.dfCache == nil {
		e.dfCache = make(map[int]float64)
	}

	var pv float64
	// daysToPayment считается в самом потоке (CashFlow), так что мы не тратим время на time.Sub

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

// EvaluatePortfolio оставляем как есть для совместимости, но он тоже может быть дженериком.
func EvaluatePortfolio[T Flow](e *Engine, flows []T, curve CurveProvider) (PortfolioResult, error) {
	result := PortfolioResult{
		DealPVs: make(map[int]float64),
	}

	if len(flows) == 0 {
		return result, nil
	}

	flowsByDeal := make(map[int][]T)
	for _, f := range flows {
		flowsByDeal[f.GetDealID()] = append(flowsByDeal[f.GetDealID()], f)
	}

	for dealID, dealFlows := range flowsByDeal {
		pv, err := CalculatePV(e, dealFlows, curve)
		if err != nil {
			return result, fmt.Errorf("deal %d: %w", dealID, err)
		}
		result.DealPVs[dealID] = pv
		result.TotalPV += pv
	}

	result.DealsCount = len(flowsByDeal)
	return result, nil
}