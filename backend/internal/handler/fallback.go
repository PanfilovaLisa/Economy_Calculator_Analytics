package handler

import (
	"analytics/internal/cashflow"
	"analytics/internal/valuation"
)

func fallbackTestCurves() cashflow.CurveSet {
	return cashflow.CurveSet{
		baselineScenario: &valuation.FlatCurve{AnnualRate: 0.15, Scenario: baselineScenario},
		"Parallel_Up":    &valuation.FlatCurve{AnnualRate: 0.17, Scenario: "Parallel_Up"},
		"Parallel_Down":  &valuation.FlatCurve{AnnualRate: 0.13, Scenario: "Parallel_Down"},
		"Short_Up":       &valuation.FlatCurve{AnnualRate: 0.165, Scenario: "Short_Up"},
		"Short_Down":     &valuation.FlatCurve{AnnualRate: 0.135, Scenario: "Short_Down"},
		"Steepener":      &valuation.FlatCurve{AnnualRate: 0.155, Scenario: "Steepener"},
		"Flattener":      &valuation.FlatCurve{AnnualRate: 0.145, Scenario: "Flattener"},
	}
}
