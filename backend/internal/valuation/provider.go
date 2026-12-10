package valuation

import (
	"fmt"
	"math"

	"analytics/internal/cashflow"
)

const BaselineScenario = "Baseline"

var StressScenarios = []string{
	"Parallel_Up",
	"Parallel_Down",
	"Short_Up",
	"Short_Down",
	"Steepener",
	"Flattener",
}

type DealValuation struct {
	NPV          map[string]float64
	NPVByBucket  map[string]map[string]float64
	DNPV         map[string]float64
	DNPVByBucket map[string]map[string]float64
	EC           float64
}

type DealValuer interface {
	EvaluateDeal(
		deal cashflow.Deal,
		flowsByScenario map[string][]cashflow.CashFlow,
		curves cashflow.CurveSet,
		includeBuckets bool,
	) (DealValuation, error)
}

type Provider struct{}

func NewProvider() *Provider {
	return &Provider{}
}

func (p *Provider) EvaluateDeal(
	deal cashflow.Deal,
	flowsByScenario map[string][]cashflow.CashFlow,
	curves cashflow.CurveSet,
	includeBuckets bool,
) (DealValuation, error) {
	res := DealValuation{
		NPV:  make(map[string]float64, len(curves)),
		DNPV: make(map[string]float64, len(StressScenarios)),
	}
	if includeBuckets {
		res.NPVByBucket = make(map[string]map[string]float64, len(curves))
		res.DNPVByBucket = make(map[string]map[string]float64, len(StressScenarios))
	}

	for scenName, curve := range curves {
		flows, ok := flowsByScenario[scenName]
		if !ok {
			flows = flowsByScenario[BaselineScenario]
		}

		localEngine := NewEngine()

		if includeBuckets {
			pvTotal, buckets, err := calculatePVWithBuckets(localEngine, flows, curve)
			if err != nil {
				return DealValuation{}, fmt.Errorf("scenario %s: %w", scenName, err)
			}
			res.NPV[scenName] = Round2(pvTotal)
			rb := make(map[string]float64, len(buckets))
			for b, v := range buckets {
				rb[b] = Round2(v)
			}
			res.NPVByBucket[scenName] = rb
		} else {
			pv, err := CalculatePV(localEngine, flows, curve)
			if err != nil {
				return DealValuation{}, fmt.Errorf("scenario %s: %w", scenName, err)
			}
			res.NPV[scenName] = Round2(pv)
		}
	}

	baseNPV := res.NPV[BaselineScenario]
	ec := 0.0
	for _, scen := range StressScenarios {
		scenNPV, ok := res.NPV[scen]
		if !ok {
			continue
		}
		dnpv := Round2(scenNPV - baseNPV)
		res.DNPV[scen] = dnpv
		if dnpv < ec {
			ec = dnpv
		}

		if includeBuckets {
			baseB := res.NPVByBucket[BaselineScenario]
			scenB := res.NPVByBucket[scen]
			dBuckets := make(map[string]float64, len(baseB)+len(scenB))
			for b, v := range scenB {
				dBuckets[b] = Round2(v - baseB[b])
			}
			for b, v := range baseB {
				if _, ok := dBuckets[b]; !ok {
					dBuckets[b] = Round2(-v)
				}
			}
			res.DNPVByBucket[scen] = dBuckets
		}
	}
	res.EC = Round2(ec)

	return res, nil
}

func calculatePVWithBuckets(
	e *Engine,
	flows []cashflow.CashFlow,
	curve CurveProvider,
) (float64, map[string]float64, error) {
	if len(flows) == 0 {
		return 0, map[string]float64{}, nil
	}
	if e.dfCache == nil {
		e.dfCache = make(map[int]float64)
	}

	buckets := make(map[string]float64)
	var total float64

	for _, f := range flows {
		amount := f.GetPaymentAmount()
		if amount == 0 {
			continue
		}
		days := f.GetDaysToPayment()
		if days < 0 {
			continue
		}

		df, ok := e.dfCache[days]
		if !ok {
			tenor := float64(days) / 365.0
			var err error
			df, err = curve.GetDiscountFactor(tenor)
			if err != nil {
				return 0, nil, fmt.Errorf("discount factor: %w", err)
			}
			e.dfCache[days] = df
		}
		if df == 0 {
			continue
		}

		discounted := amount * df
		total += discounted
		buckets[f.TimeBucket] += discounted
	}

	return total, buckets, nil
}

func Round2(x float64) float64 {
	return math.Round(x*100) / 100
}
