package cashflow

import (
	"math"
	"time"
)

type CurveProvider interface {
	GetScenarioName() string
	GetDiscountFactor(targetTenor float64) (float64, error)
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
	return m.Rates[in.Deal.BehaviorModelCd]
}

func calcPrepayment(bm BehaviorModel, in PrepaymentInput) float64 {
	if bm == nil || in.RemainingBalance <= 0 || in.Deal.BehaviorModelCd == "" {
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

	var smm float64
	if cpr >= 1.0 {
		smm = 1.0
	} else {
		smm = -math.Expm1(math.Log1p(-cpr) * yearFrac)
	}

	prep := roundMoney(in.RemainingBalance * smm)
	if prep > in.RemainingBalance {
		return roundMoney(in.RemainingBalance)
	}
	return prep
}
