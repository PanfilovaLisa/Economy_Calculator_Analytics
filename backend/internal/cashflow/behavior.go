package cashflow

import (
	"math"
	"strings"
	"time"
)

type CurveProvider interface {
	GetScenarioName() string
	GetDiscountFactor(targetTenor float64) (float64, error)
}

// вычисляет подразумеваемую форвардную ставку на период [from, to]
func forwardRateFromCurve(curve CurveProvider, reportDate, from, to time.Time, conv string) (float64, bool) {
	if curve == nil {
		return 0, false
	}
	tau := YearFraction(from, to, conv)
	if tau <= 0 {
		return 0, false
	}

	t1 := YearFraction(reportDate, from, conv)
	t2 := YearFraction(reportDate, to, conv)

	df1 := 1.0
	if t1 > 0 {
		var err error
		df1, err = curve.GetDiscountFactor(t1)
		if err != nil || df1 <= 0 {
			return 0, false
		}
	}

	df2, err := curve.GetDiscountFactor(t2)
	if err != nil || df2 <= 0 {
		return 0, false
	}

	return (df1/df2 - 1.0) / tau, true
}

type PrepaymentInput struct {
	Deal             Deal
	CurrentRate      float64
	RemainingBalance float64
	FromDate         time.Time
	ToDate           time.Time
	DayConvention    string
	Curve            CurveProvider
}

type BehaviorModel interface {
	CalcCPR(in PrepaymentInput) float64
}

type ConstantBehaviorModel struct {
	Rates map[string]float64
}

func NewDefaultConstantBehaviorModel() *ConstantBehaviorModel {
	return &ConstantBehaviorModel{
		Rates: map[string]float64{
			"PREPAYMENT_CONSUMER": 0.15,
			"PREPAYMENT_MORTGAGE": 0.10,
			"PREPAYMENT_AUTO":     0.12,
			"PREPAYMENT_MR8_CRED": 0.08,
			"PREPAYMENT_MR8_DEP":  0.05,
		},
	}
}

// Заглушка для MVP
func (m *ConstantBehaviorModel) CalcCPR(in PrepaymentInput) float64 {
	code := strings.ToUpper(strings.TrimSpace(in.Deal.BehaviorModelCd))
	return m.Rates[code]
}

func calcPrepayment(bm BehaviorModel, in PrepaymentInput) float64 {
	if bm == nil || in.RemainingBalance <= 0 {
		return 0
	}

	cpr := bm.CalcCPR(in)
	if cpr <= 0 {
		return 0
	}

	yearFrac := YearFraction(in.FromDate, in.ToDate, in.DayConvention)
	if yearFrac <= 0 {
		return 0
	}

	// Перевод годовой ставки CPR в ставку за период (SMM)
	smm := 1 - math.Pow(1-cpr, yearFrac)
	prep := roundMoney(in.RemainingBalance * smm)

	if prep > in.RemainingBalance {
		return roundMoney(in.RemainingBalance)
	}
	return prep
}
