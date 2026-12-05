package cashflow

import (
	"fmt"
	"time"
)

type ScheduleItem struct {
	Date    time.Time
	Value   float64
	IsClose bool
}

func (si ScheduleItem) IsZero() bool {
	return si.Date.IsZero()
}

type Schedules struct {
	Principal       []ScheduleItem
	PrincipalPeriod string

	Interest       []ScheduleItem
	InterestPeriod string

	Repricing       []ScheduleItem
	RepricingPeriod string
	FixedSteps      []ScheduleItem

	SubInterest        []ScheduleItem
	SubInterestPeriod  string
	SubRepricing       []ScheduleItem
	SubRepricingPeriod string
}

func buildBaseSchedules(deal Deal, ctx flowContext) (Schedules, bool, error) {
	principal, pPeriod, err := buildPrincipal(deal, ctx)
	if err != nil {
		return Schedules{}, false, err
	}

	interest, iPeriod, err := buildInterest(deal, ctx)
	if err != nil {
		return Schedules{}, false, err
	}

	if len(principal) == 0 {
		if deal.Discriminator == DiscSIMPLE {
			principal = []ScheduleItem{{ctx.StartDate, -1, false}, {deal.MaturityDate, 0, true}}
			pPeriod = "ENDDATE"
		} else {
			if len(interest) != 0 {
				principal = interest
				pPeriod = iPeriod
			} else {
				principal = []ScheduleItem{{ctx.StartDate, -1, false}, {deal.MaturityDate, 0, true}}
				pPeriod = "ENDDATE"
			}
		}
	}
	if len(interest) == 0 {
		if len(principal) != 0 {
			interest = principal
			iPeriod = pPeriod
		} else {
			interest = []ScheduleItem{{ctx.StartDate, -1, false}, {deal.MaturityDate, 0, false}}
			iPeriod = "ENDDATE"
		}
	}

	sched := Schedules{
		Principal:       principal,
		PrincipalPeriod: pPeriod,
		Interest:        interest,
		InterestPeriod:  iPeriod,
	}

	subInterest, subIPeriod, err := buildSubInterest(deal, ctx)
	if err != nil {
		return Schedules{}, false, err
	}
	if len(subInterest) == 0 {
		return sched, false, nil
	}

	sched.SubInterest = subInterest
	sched.SubInterestPeriod = subIPeriod
	return sched, true, nil
}

func buildRepricingSchedules(deal Deal, ctx flowContext, base Schedules) (Schedules, error) {
	sched := base

	minAccrualStart := sched.Principal[0].Date
	if sched.Interest[0].Date.Before(minAccrualStart) {
		minAccrualStart = sched.Interest[0].Date
	}

	if deal.RateType == RateFloat {
		repricing, rPeriod, err := buildFloatRepricing(deal, ctx, minAccrualStart)
		if err != nil {
			return Schedules{}, err
		}
		sched.Repricing = repricing
		sched.RepricingPeriod = rPeriod
	} else {
		fixedRepricing, err := buildFixedRepricing(deal.MaturityDate, minAccrualStart, deal.RepricingRateFixed)
		if err != nil {
			return Schedules{}, err
		}
		sched.FixedSteps = fixedRepricing
	}

	if ctx.hasSub && deal.SubRateTypeCd == RateFloat {
		subMinAccrualStart := sched.Principal[0].Date
		if sched.SubInterest[0].Date.Before(subMinAccrualStart) {
			subMinAccrualStart = sched.SubInterest[0].Date
		}
		subRepricing, subRPeriod, err := buildSubFloatRepricing(deal, ctx, subMinAccrualStart)
		if err != nil {
			return Schedules{}, err
		}
		sched.SubRepricing = subRepricing
		sched.SubRepricingPeriod = subRPeriod
	}

	return sched, nil
}


func filterManual(manual []ScheduleItem, maturity, start time.Time, isRepricing bool) ([]ScheduleItem, error) {
	dates := make([]ScheduleItem, 0, len(manual)+4)
	prev := ScheduleItem{}
	for _, item := range manual {
		if prev == item {
			continue
		}
		if item.Date.After(maturity) {
			if len(dates) == 0 && !isRepricing {
				return nil, fmt.Errorf("all payments > maturity")
			}
			break
		}
		if !item.Date.Before(start) {
			if len(dates) == 0 {
				if isRepricing {
					if prev.IsZero() {
						dates = append(dates, ScheduleItem{Date: start, Value: -1})
					} else {
						dates = append(dates, prev)
					}
				} else {
					if prev.IsZero() {
						dates = append(dates, ScheduleItem{Date: start, Value: -1})
					} else {
						dates = append(dates, ScheduleItem{Date: prev.Date, Value: -1})
					}
				}
			}
			dates = append(dates, item)
		}
		prev = item
	}
	return dates, nil
}

// строит расписание для тела
// только для simple расматриваем ручные графики, все остальные только по правилу
func buildPrincipal(deal Deal, ctx flowContext) ([]ScheduleItem, string, error) {
	if deal.Discriminator == DiscSIMPLE {
		manual, err := parseManualSchedule(deal.ManualPrincipalPayment)
		if err != nil {
			return nil, "", fmt.Errorf("principal_payment: %w", err)
		}

		if len(manual) > 0 {
			dates, err := filterManual(manual, deal.MaturityDate, ctx.StartDate, false)
			if err != nil {
				return nil, "", fmt.Errorf("principal_payment: %w", err)
			}
			if !dates[len(dates)-1].Date.Equal(deal.MaturityDate) {
				dates = append(dates, ScheduleItem{Date: deal.MaturityDate, Value: 0})
			}
			dates[len(dates)-1].IsClose = true
			return dates, "", nil
		}
		return []ScheduleItem{{ctx.StartDate, -1, false}, {deal.MaturityDate, 0, true}}, "ENDDATE", nil
	}

	anchorDay, hasAnchor := getAnchor(deal.RegularPayDayNum, deal.RegularPayStart)
	//RegularPayStart если этого нет, то просто считаю, что правило не задано
	if deal.RegularPayPeriod != "" && hasAnchor && deal.RegularPayStart != nil {
		if deal.RegularPayPeriod == "ENDDATE" {
			return []ScheduleItem{{ctx.StartDate, -1, false}, {deal.MaturityDate, 0, true}}, "ENDDATE", nil
		}
		dates, err := buildSchedule(*deal.RegularPayStart, deal.MaturityDate, ctx.StartDate, deal.RegularPayPeriod, anchorDay)
		if err != nil {
			return nil, "", fmt.Errorf("principal_payment: %w", err)
		}
		if !dates[len(dates)-1].Date.Equal(deal.MaturityDate) {
			dates[len(dates)-1].Date = deal.MaturityDate
		}
		dates[len(dates)-1].IsClose = true
		return dates, deal.RegularPayPeriod, nil
	}
	return nil, "", nil // ничего не задано
}

// строит расписание для процентов
// только для simple расматриваем ручные графики, все остальные только по правилу
func buildInterest(deal Deal, ctx flowContext) ([]ScheduleItem, string, error) {
	if deal.Discriminator == DiscSIMPLE {
		manual, err := parseManualDates(deal.ManualInterestPayment)
		if err != nil {
			return nil, "", fmt.Errorf("interest_payment: %w", err)
		}

		if len(manual) > 0 {
			dates, err := filterManual(manual, deal.MaturityDate, ctx.StartDate, false)
			if err != nil {
				return nil, "", fmt.Errorf("interest_payment: %w", err)
			}
			if !dates[len(dates)-1].Date.Equal(deal.MaturityDate) {
				dates = append(dates, ScheduleItem{Date: deal.MaturityDate, Value: 0})
			}
			return dates, "", nil
		}
	}

	anchorDay, hasAnchor := getAnchor(deal.InterestPayDayNum, deal.InterestPayStart)
	//InterestPayStart если этого нет, то просто считаю, что правило не задано
	if deal.InterestPayPeriod != "" && hasAnchor && deal.InterestPayStart != nil {
		if deal.InterestPayPeriod == "ENDDATE" {
			return []ScheduleItem{{ctx.StartDate, -1, false}, {deal.MaturityDate, 0, false}}, "ENDDATE", nil
		}
		dates, err := buildSchedule(*deal.InterestPayStart, deal.MaturityDate, ctx.StartDate, deal.InterestPayPeriod, anchorDay)
		if err != nil {
			return nil, "", fmt.Errorf("interest_payment: %w", err)
		}
		if !dates[len(dates)-1].Date.Equal(deal.MaturityDate) {
			dates[len(dates)-1].Date = deal.MaturityDate
		}
		return dates, deal.InterestPayPeriod, nil
	}
	return nil, "", nil // ничего не задано
}

// для поля repricing_dttm_rate_schedule_fixed
// если ставка FIXED, то на поля repricing_dttm_schedule и repricing_dttm_rate_schedule не обращаем внимания
// и при fixed итоговая ставка равна ставке, либо interest rate либо полученной ставке из этого расписания
// sched[0].Value = -1 если этой даты не было в расписании и она была добавлена программой
func buildFixedRepricing(maturity, start time.Time, repricingRateFixed string) ([]ScheduleItem, error) {
	manual, err := parseManualSchedule(repricingRateFixed)
	if err != nil {
		return nil, fmt.Errorf("fixed_repricing: %w", err)
	}

	if len(manual) > 0 {
		dates, err := filterManual(manual, maturity, start, true)
		if err != nil {
			return nil, fmt.Errorf("fixed_repricing: %w", err)
		}
		return dates, nil
	}

	return nil, nil
}

// даты либо по правилу, либо по repricing_dttm_schedule, тогда ставки из cbkey
// либо если есть repricing_dttm_rate_schedule и даты, и ставки отсюда
func buildFloatRepricing(deal Deal, ctx flowContext, start time.Time) ([]ScheduleItem, string, error) {
	manual, err := parseManualSchedule(deal.RepricingRateFloat)
	if err != nil {
		return nil, "", fmt.Errorf("float_repricing: %w", err)
	}
	if len(manual) > 0 {
		dates, err := filterManual(manual, deal.MaturityDate, start, true)
		if err != nil {
			return nil, "", fmt.Errorf("float_repricing: %w", err)
		}

		if len(dates) > 1 && dates[len(dates)-1].Date.Equal(deal.MaturityDate) {
			dates = dates[:len(dates)-1]
		}

		for i := range dates {
			if i == 0 && dates[i].Value == -1 {
				continue
			}
			raw := deal.InterestRate + dates[i].Value
			dates[i].Value = clampRate(raw, deal.CapLimitInterestRate, deal.FloorLimitInterestRate)
		}

		return dates, "", nil
	}

	manual, err = parseManualDates(deal.RepricingDttmFloat)
	if err != nil {
		return nil, "", fmt.Errorf("float_repricing: %w", err)
	}
	if len(manual) > 0 {
		dates, err := filterManual(manual, deal.MaturityDate, start, true)
		if err != nil {
			return nil, "", fmt.Errorf("float_repricing: %w", err)
		}

		if len(dates) > 1 && dates[len(dates)-1].Date.Equal(deal.MaturityDate) {
			dates = dates[:len(dates)-1]
		}

		for i := range dates {
			if deal.BaseIndicatorRate != nil && *deal.BaseIndicatorRate != 0 {
				if !dates[i].Date.After(deal.ReportDate) && (len(dates) == 1 || (i != len(dates)-1 && dates[i+1].Date.After(deal.ReportDate))) {
					dates[i].Value = 0
					raw := deal.InterestRate + *deal.BaseIndicatorRate
					dates[i].Value = clampRate(raw, deal.CapLimitInterestRate, deal.FloorLimitInterestRate)
					continue
				}
			}
			if i == 0 && dates[i].Value == -1 {
				continue
			}

			endDt := nextRepricingEndDate(dates, i, "", 0, deal.MaturityDate)
			idx, err := resolveFloatIndexRate(dates[i].Date, endDt, ctx.IndicatorLag, deal.ReportDate, ctx, ctx.Indices)
			if err != nil {
				return nil, "", fmt.Errorf("float_repricing: %w", err)
			}
			raw := deal.InterestRate + idx
			dates[i].Value = clampRate(raw, deal.CapLimitInterestRate, deal.FloorLimitInterestRate)
		}

		return dates, "", nil
	}

	anchorDay, hasAnchor := getAnchor(deal.RepricingRuleDayNum, deal.RepricingRuleStart)
	//RepricingRuleStart если этого нет, то просто считаю, что правило не задано
	if deal.RepricingRulePeriod != "" && deal.RepricingRulePeriod != "ENDDATE" && hasAnchor && deal.RepricingRuleStart != nil {
		var dates []ScheduleItem
		dates, err = buildSchedule(*deal.RepricingRuleStart, deal.MaturityDate, start, deal.RepricingRulePeriod, anchorDay)
		if err != nil {
			return nil, "", fmt.Errorf("float_repricing: %w", err)
		}

		if len(dates) > 1 && dates[len(dates)-1].Date.Equal(deal.MaturityDate) {
			dates = dates[:len(dates)-1]
		}

		dates[0].Value = 0

		//дальше ищем в cbkey ставки которые актуальны на дату и заполняем value
		for i := range dates {
			if deal.BaseIndicatorRate != nil && *deal.BaseIndicatorRate != 0  {
				if !dates[i].Date.After(deal.ReportDate) && (len(dates) == 1 || (i != len(dates)-1 && dates[i+1].Date.After(deal.ReportDate))) {
					dates[i].Value = 0
					raw := deal.InterestRate + *deal.BaseIndicatorRate
					dates[i].Value = clampRate(raw, deal.CapLimitInterestRate, deal.FloorLimitInterestRate)
					continue
				}
			}
			endDt := nextRepricingEndDate(dates, i, deal.RepricingRulePeriod, anchorDay, deal.MaturityDate)
			idx, err := resolveFloatIndexRate(dates[i].Date, endDt, ctx.IndicatorLag, deal.ReportDate, ctx, ctx.Indices)
			if err != nil {
				return nil, "", fmt.Errorf("float_repricing: %w", err)
			}
			raw := deal.InterestRate + idx
			dates[i].Value = clampRate(raw, deal.CapLimitInterestRate, deal.FloorLimitInterestRate)
		}

		return dates, deal.RepricingRulePeriod, nil
	}

	//ничего не задано или enddate, делаем чтобы репрайсинг менялся только в дату начала
	dates := []ScheduleItem{{start, 0, false}}

	if deal.BaseIndicatorRate != nil {
		raw := deal.InterestRate + *deal.BaseIndicatorRate
		dates[0].Value = clampRate(raw, deal.CapLimitInterestRate, deal.FloorLimitInterestRate)
		return dates, "", nil
	}
	endDt := deal.MaturityDate
	idx, err := resolveFloatIndexRate(dates[0].Date, endDt, ctx.IndicatorLag, deal.ReportDate, ctx, ctx.Indices)
	if err != nil {
		return nil, "", fmt.Errorf("float_repricing: %w", err)
	}
	raw := deal.InterestRate + idx
	dates[0].Value = clampRate(raw, deal.CapLimitInterestRate, deal.FloorLimitInterestRate)

	return dates, "", nil
}

// строит расписание для sub-процентов
func buildSubInterest(deal Deal, ctx flowContext) ([]ScheduleItem, string, error) {
	anchorDay, hasAnchor := getAnchor(deal.SubPaymentRuleDayNum, deal.SubPaymentRuleStartDttm)
	//SubPaymentRuleStartDttm если этого нет, то просто считаю, что правило не задано
	if deal.SubPaymentRulePeriodCd != "" && hasAnchor && deal.SubPaymentRuleStartDttm != nil {
		if deal.SubPaymentRulePeriodCd == "ENDDATE" {
			return []ScheduleItem{{ctx.StartDate, -1, false}, {deal.MaturityDate, 0, false}}, "ENDDATE", nil
		}
		dates, err := buildSchedule(*deal.SubPaymentRuleStartDttm, deal.MaturityDate, ctx.StartDate, deal.SubPaymentRulePeriodCd, anchorDay)
		if err != nil {
			return nil, "", fmt.Errorf("sub_interest_payment: %w", err)
		}
		if !dates[len(dates)-1].Date.Equal(deal.MaturityDate) {
			dates[len(dates)-1].Date = deal.MaturityDate
		}
		return dates, deal.SubPaymentRulePeriodCd, nil
	}
	return nil, "", nil // ничего не задано
}

// строит расписание для sub-repricing (только по правилу)
func buildSubFloatRepricing(deal Deal, ctx flowContext, start time.Time) ([]ScheduleItem, string, error) {
	if deal.SubInterestRate == nil {
		return nil, "", fmt.Errorf("sub_float_repricing: no SubInterestRate")
	}
	anchorDay, hasAnchor := getAnchor(deal.SubRepricingRuleDayNum, deal.SubRepricingRuleStartDttm)
	//SubRepricingRuleStartDttm если этого нет, то просто считаю, что правило не задано
	if deal.SubRepricingRulePeriodCd != "" && deal.SubRepricingRulePeriodCd != "ENDDATE" && hasAnchor && deal.SubRepricingRuleStartDttm != nil {
		dates, err := buildSchedule(*deal.SubRepricingRuleStartDttm, deal.MaturityDate, start, deal.SubRepricingRulePeriodCd, anchorDay)
		if err != nil {
			return nil, "", fmt.Errorf("float_repricing: %w", err)
		}
		
		if ctx.SubRepricingFirstEventFlg {
			dates[0].Value = 0
		}

		coefIdx := 1.0
		if deal.SubCoeffIndex != nil {
			coefIdx = *deal.SubCoeffIndex
		}

		if len(dates) > 1 && dates[len(dates)-1].Date.Equal(deal.MaturityDate) {
			dates = dates[:len(dates)-1]
		}

		for i := range dates {
			if i == 0 && dates[i].Value == -1 {
				continue
			}
			endDt := nextRepricingEndDate(dates, i, deal.SubRepricingRulePeriodCd, anchorDay, deal.MaturityDate)
			idx, err := resolveFloatIndexRate(dates[i].Date, endDt, ctx.SubIndicatorLag, deal.ReportDate, ctx, ctx.SubIndices)
			if err != nil {
				return nil, "", fmt.Errorf("sub_float_repricing: %w", err)
			}
			raw := *deal.SubInterestRate + idx*coefIdx
			dates[i].Value = clampRate(raw, deal.SubCapLimitInterestRate, deal.SubFloorLimitInterestRate)
		}

		return dates, deal.SubRepricingRulePeriodCd, nil
	}

	dates := []ScheduleItem{{start, 0, false}}

	coefIdx := 1.0
	if deal.SubCoeffIndex != nil {
		coefIdx = *deal.SubCoeffIndex
	}

	endDt := deal.MaturityDate
	idx, err := resolveFloatIndexRate(dates[0].Date, endDt, ctx.SubIndicatorLag, deal.ReportDate, ctx, ctx.SubIndices)
	if err != nil {
		return nil, "", fmt.Errorf("sub_float_repricing: %w", err)
	}
	raw := *deal.SubInterestRate + idx*coefIdx
	dates[0].Value = clampRate(raw, deal.SubCapLimitInterestRate, deal.SubFloorLimitInterestRate)

	return dates, "", nil
}
