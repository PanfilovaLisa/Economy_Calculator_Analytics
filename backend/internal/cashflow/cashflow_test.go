package cashflow

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"
)

// Тест самой YearFraction на всех граничных случаях ACT/ACT ISDA
func TestYearFraction_AllCases(t *testing.T) {
	cases := []struct {
		name string
		s, e time.Time
		conv string
		want float64
	}{
		{
			name: "LeapTransition_Deal4_Dec30_Jan30",
			s:    time.Date(2023, 12, 30, 0, 0, 0, 0, time.UTC),
			e:    time.Date(2024, 1, 30, 0, 0, 0, 0, time.UTC),
			conv: "ACT/ACT ISDA",
			want: 1.0/365.0 + 30.0/366.0,
		},
		{
			name: "LeapTransition_Deal1_Dec11_Jan11",
			s:    time.Date(2023, 12, 11, 0, 0, 0, 0, time.UTC),
			e:    time.Date(2024, 1, 11, 0, 0, 0, 0, time.UTC),
			conv: "ACT/ACT ISDA",
			want: 20.0/365.0 + 11.0/366.0,
		},
		{
			name: "ExitLeapYear_Dec30_2024_Jan30_2025",
			s:    time.Date(2024, 12, 30, 0, 0, 0, 0, time.UTC),
			e:    time.Date(2025, 1, 30, 0, 0, 0, 0, time.UTC),
			conv: "ACT/ACT ISDA",
			want: 1.0/366.0 + 30.0/365.0,
		},
		{
			name: "InsideLeapYear_Jan30_Feb29_2024",
			s:    time.Date(2024, 1, 30, 0, 0, 0, 0, time.UTC),
			e:    time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC),
			conv: "ACT/ACT ISDA",
			want: 30.0 / 366.0,
		},
		{
			name: "LocalTimezoneMSK_NoShift",
			s:    time.Date(2023, 12, 30, 0, 0, 0, 0, time.FixedZone("MSK", 3*3600)),
			e:    time.Date(2024, 1, 30, 0, 0, 0, 0, time.FixedZone("MSK", 3*3600)),
			conv: "ACT/ACT ISDA",
			want: 1.0/365.0 + 30.0/366.0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := YearFraction(tc.s, tc.e, tc.conv)
			if math.Abs(got-tc.want) > 1e-12 {
				t.Errorf("%s: got %.12f, want %.12f (diff=%.12f)", tc.name, got, tc.want, got-tc.want)
			}
		})
	}
}

// 2. Сквозной тест: парсинг строки CSV -> prepareBaseContext -> applyScenario -> generateAnnFlows
func TestEndToEnd_Deal1_And_Deal4(t *testing.T) {
	csvInput := strings.Join([]string{
		"report_dttm;discriminator;deal_id;currency_id;start_principal_amt;current_principal_amt;deal_dttm;maturity_dttm;deal_report_dttm;rate_type_cd;interest_rate;base_indicator;base_indicator_rate;day_convention_cd;accrued_interest;interest_payment_rule_start_dttm;interest_payment_rule_period_cd;interest_payment_rule_day_num;regular_payment_rule_start_dttm;regular_payment_rule_period_cd;regular_payment_rule_day_num;repricing_rule_start_dttm;repricing_rule_period_cd;repricing_rule_day_num;repricing_dttm_schedule;repricing_dttm_rate_schedule;repricing_dttm_rate_schedule_fixed;product;behavior_model_cd;interest_payment;principal_payment;cap_limit_interest_rate;floor_limit_interest_rate;sub_rate_type_cd;sub_interest_rate;sub_float_indicator;sub_payment_rule_period_cd;sub_payment_rule_day_num;sub_payment_rule_start_dttm;sub_repricing_rule_start_dttm;sub_repricing_rule_period_cd;sub_repricing_rule_day_num;sub_cap_limit_interest_rate;sub_floor_limit_interest_rate;sub_coeff_index;sub_repricing_rule_first_event_flg;indicator_lag_cd;sub_indicator_lag_cd",
		"2022-08-31;ANN;1;RUB;5877777;5867055.19;2022-08-30;2042-11-11;2022-08-31;FIXED;0.07;;;ACT/ACT ISDA;;2022-08-11;1M;11;2022-08-11;1M;11;;;;;;;;;;;;;;;;;;;;;;;;;;;",
		"2022-08-31;ANN;4;RUB;3333333;3332982.50;2022-04-29;2060-04-30;2022-08-31;FIXED;0.11;;;ACT/ACT ISDA;;2022-08-30;1M;30;2022-08-30;1M;30;;;;;;;;;;;;;;;;;;;;;;;;;;;",
	}, "\n")

	ch := make(chan Deal, 10)
	go func() {
		defer close(ch)
		errs, err := StreamDeals(context.Background(), strings.NewReader(csvInput), ch, 10)
		if err != nil || len(errs) > 0 {
			t.Errorf("StreamDeals failed: err=%v, rowErrs=%v", err, errs)
		}
	}()

	expectedJan2024 := map[int]struct {
		date     string
		interest float64
		balance  float64
	}{
		1: {date: "2024-01-11", interest: 33756.48, balance: 5671970.87},
		4: {date: "2024-01-30", interest: 30975.31, balance: 3324249.81},
	}

	for deal := range ch {
		baseCtx, err := prepareBaseContext(context.Background(), deal, nil, nil)
		if err != nil {
			t.Fatalf("deal %d prepareBaseContext: %v", deal.DealID, err)
		}
		ctx, err := applyScenario(baseCtx, baseCtx.schedules, deal, nil)
		if err != nil {
			t.Fatalf("deal %d applyScenario: %v", deal.DealID, err)
		}
		flows, err := generateAnnFlows(deal, ctx, nil)
		if err != nil {
			t.Fatalf("deal %d generateAnnFlows: %v", deal.DealID, err)
		}

		exp := expectedJan2024[deal.DealID]
		found := false
		for _, cf := range flows {
			dtStr := cf.PaymentDate.Format("2006-01-02")
			if dtStr == exp.date && cf.PaymentType == TypeInterestPayment {
				gotInt := math.Round(cf.InterestAmount*100) / 100
				if gotInt != exp.interest {
					t.Errorf("Deal %d (%s) interest: got %.2f, want %.2f", deal.DealID, dtStr, gotInt, exp.interest)
				}
				found = true
			}
			if dtStr == exp.date && cf.PaymentType == TypePrincipalPayment {
				gotBal := math.Round(cf.RemainingBalance*100) / 100
				if gotBal != exp.balance {
					t.Errorf("Deal %d (%s) balance: got %.2f, want %.2f", deal.DealID, dtStr, gotBal, exp.balance)
				}
			}
		}
		if !found {
			t.Errorf("Deal %d: payment date %s not found", deal.DealID, exp.date)
		}
	}
}