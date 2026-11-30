package cashflow

import (
	"math"
	"strings"
	"time"
)

//точка кривой доходности из API (/curves/processed)
type CurvePoint struct {
	Tenor          float64 // срок в годах (0.25, 1.0, 5.0 и т.д.)
	YieldRate      float64 // рыночная/шоковая ставка в долях (напр. 0.1406)
	DiscountFactor float64
}

//кривая конкретного сценария
type ScenarioCurve struct {
	Scenario string
	Points   []CurvePoint // отсортированы по Tenor по возрастанию
}

//линейная интерполяция рыночной ставки на срок tauYears (в годах)
func (c ScenarioCurve) MarketRateAt(tauYears float64) float64 {
	if len(c.Points) == 0 {
		return 0
	}
	if tauYears <= c.Points[0].Tenor {
		return c.Points[0].YieldRate
	}
	last := c.Points[len(c.Points)-1]
	if tauYears >= last.Tenor {
		return last.YieldRate
	}
	for i := 1; i < len(c.Points); i++ {
		p0, p1 := c.Points[i-1], c.Points[i]
		if tauYears <= p1.Tenor {
			w := (tauYears - p0.Tenor) / (p1.Tenor - p0.Tenor)
			return p0.YieldRate + w*(p1.YieldRate-p0.YieldRate)
		}
	}
	return last.YieldRate
}

type PrepaymentInput struct {
	Deal             Deal
	CurrentRate      float64 
	RemainingBalance float64
	FromDate         time.Time
	ToDate           time.Time
	DayConvention    string 
	Curve            ScenarioCurve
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

//Заглушка для MVP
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