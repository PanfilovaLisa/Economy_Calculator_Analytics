package handler

import (
	"fmt"
	"math"

	"analytics/internal/cashflow"
	"analytics/internal/valuation"
)

//весь этот файл нужно убрать и подключить valution
func buildFallbackTestCurves() cashflow.CurveSet {
	return cashflow.CurveSet{
		"Baseline":      &valuation.FlatCurve{AnnualRate: 0.15, Scenario: "Baseline"},
		"Parallel_Up":   &valuation.FlatCurve{AnnualRate: 0.17, Scenario: "Parallel_Up"},
		"Parallel_Down": &valuation.FlatCurve{AnnualRate: 0.13, Scenario: "Parallel_Down"},
		"Short_Up":      &valuation.FlatCurve{AnnualRate: 0.165, Scenario: "Short_Up"},
		"Short_Down":    &valuation.FlatCurve{AnnualRate: 0.135, Scenario: "Short_Down"},
		"Steepener":     &valuation.FlatCurve{AnnualRate: 0.155, Scenario: "Steepener"},
		"Flattener":     &valuation.FlatCurve{AnnualRate: 0.145, Scenario: "Flattener"},
	}
}

type defaultValuationStub struct{}

func (s *defaultValuationStub) EvaluateDeal(
	deal cashflow.Deal,
	flowsByScenario map[string][]cashflow.CashFlow,
	curves cashflow.CurveSet,
	includeBuckets bool,
) (DealValuationResult, error) {
	res := DealValuationResult{
		NPV:  make(map[string]float64, len(curves)),
		DNPV: make(map[string]float64, len(stressScenarios)),
	}
	if includeBuckets {
		res.NPVByBucket = make(map[string]map[string]float64, len(curves))
		res.DNPVByBucket = make(map[string]map[string]float64, len(stressScenarios))
	}

	for scenName, curve := range curves {
		flows, ok := flowsByScenario[scenName]
		if !ok {
			flows = flowsByScenario[baselineScenario]
		}

		var pv float64
		var buckets map[string]float64
		if includeBuckets {
			buckets = make(map[string]float64)
		}

		for i := range flows {
			amount := flows[i].GetPaymentAmount()
			if amount == 0 {
				continue
			}
			days := flows[i].GetPaymentDate().Sub(flows[i].GetReportDate()).Hours() / 24.0
			tenor := days / 365.0
			if tenor < 0 {
				continue
			}

			df, err := curve.GetDiscountFactor(tenor)
			if err != nil {
				return DealValuationResult{}, fmt.Errorf("discount factor failed: %w", err)
			}
			if df == 0 {
				continue
			}

			discounted := amount * df
			pv += discounted
			if includeBuckets {
				buckets[flows[i].TimeBucket] += discounted
			}
		}

		res.NPV[scenName] = round2(pv)
		if includeBuckets {
			for b, v := range buckets {
				buckets[b] = round2(v)
			}
			res.NPVByBucket[scenName] = buckets
		}
	}

	baseNPV := res.NPV[baselineScenario]
	ec := 0.0
	for _, scen := range stressScenarios {
		dnpv := round2(res.NPV[scen] - baseNPV)
		res.DNPV[scen] = dnpv
		if dnpv < ec {
			ec = dnpv
		}

		if includeBuckets {
			baseB := res.NPVByBucket[baselineScenario]
			scenB := res.NPVByBucket[scen]
			dBuckets := make(map[string]float64)
			for b, v := range scenB {
				dBuckets[b] = round2(v - baseB[b])
			}
			for b, v := range baseB {
				if _, exists := dBuckets[b]; !exists {
					dBuckets[b] = round2(-v)
				}
			}
			res.DNPVByBucket[scen] = dBuckets
		}
	}
	res.EC = ec

	return res, nil
}

func round2(x float64) float64 {
	return math.Round(x*100) / 100
}
