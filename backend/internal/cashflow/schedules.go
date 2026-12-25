package cashflow

import (
	"fmt"
	"strings"
	"time"
	"math"
)

const futureRepricingMarker = -2.0

type ScheduleItem struct {
	Date    time.Time
	EndDate time.Time
	Value   float64
	IsClose bool

	fwdT1     float64
	fwdT2     float64
	fwdInvTau float64
	hasFwdPre bool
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

func indicatorTenorEnd(indicator string, fixingStart time.Time) time.Time {
	code := strings.ToUpper(indicator)
	switch {
	case strings.HasSuffix(code, "1D"), code == "RUONIA":
		return fixingStart.AddDate(0, 0, 1)
	case strings.HasSuffix(code, "1M"):
		return addMonths(fixingStart, 1)
	case strings.HasSuffix(code, "3M"):
		return addMonths(fixingStart, 3)
	case strings.HasSuffix(code, "6M"):
		return addMonths(fixingStart, 6)
	case strings.HasSuffix(code, "1Y"):
		return addYears(fixingStart, 1)
	default:
		return addMonths(fixingStart, 1)
	}
}

// строит все графики (тело, проценты и сетку репрайсинга с историческими ставками) 1 раз на сделку.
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
			principal = []ScheduleItem{{Date: deal.DealDate, Value: -1}, {Date: deal.MaturityDate, IsClose: true}}
			pPeriod = "ENDDATE"
		} else if len(interest) != 0 {
			principal = interest
			pPeriod = iPeriod
		} else {
			principal = []ScheduleItem{{Date: deal.DealDate, Value: -1}, {Date: deal.MaturityDate, IsClose: true}}
			pPeriod = "ENDDATE"
		}
	}
	if len(interest) == 0 {
		if len(principal) != 0 {
			interest = principal
			iPeriod = pPeriod
		} else {
			interest = []ScheduleItem{{Date: deal.DealDate, Value: -1}, {Date: deal.MaturityDate}}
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
	hasSub := len(subInterest) > 0
	if hasSub {
		sched.SubInterest = subInterest
		sched.SubInterestPeriod = subIPeriod
	}

	minAccrualStart := sched.Principal[0].Date
	if sched.Interest[0].Date.Before(minAccrualStart) {
		minAccrualStart = sched.Interest[0].Date
	}

	if deal.RateType == RateFloat {
		repricing, rPeriod, err := buildBaseFloatRepricing(deal, ctx, minAccrualStart)
		if err != nil {
			return Schedules{}, false, err
		}
		sched.Repricing = repricing
		sched.RepricingPeriod = rPeriod
	} else {
		fixedRepricing, err := buildFixedRepricing(deal.MaturityDate, minAccrualStart, deal.RepricingRateFixed)
		if err != nil {
			return Schedules{}, false, err
		}
		sched.FixedSteps = fixedRepricing
	}

	if hasSub && deal.SubRateTypeCd == RateFloat {
		subMinAccrualStart := sched.Principal[0].Date
		if sched.SubInterest[0].Date.Before(subMinAccrualStart) {
			subMinAccrualStart = sched.SubInterest[0].Date
		}
		subRepricing, subRPeriod, err := buildBaseSubFloatRepricing(deal, ctx, subMinAccrualStart)
		if err != nil {
			return Schedules{}, false, err
		}
		sched.SubRepricing = subRepricing
		sched.SubRepricingPeriod = subRPeriod
	}

	return sched, hasSub, nil
}

// дозаполняет только будущие ставки (Value == futureRepricingMarker) под конкретную кривую ctx.Curve.
func applyScenarioRepricing(deal Deal, ctx flowContext, base Schedules, work Schedules) (Schedules, error) {
	sched := work

	if deal.RateType == RateFloat && len(work.Repricing) > 0 {
		filled, err := fillScenarioFloatRepricing(
			base.Repricing,
			work.Repricing,
			deal.BaseIndicator,
			deal.InterestRate,
			1.0,
			deal.CapLimitInterestRate,
			deal.FloorLimitInterestRate,
			ctx.IndicatorLag,
			deal.ReportDate,
			ctx,
		)
		if err != nil {
			return Schedules{}, fmt.Errorf("float_repricing: %w", err)
		}
		sched.Repricing = filled
	}

	if ctx.hasSub && deal.SubRateTypeCd == RateFloat && len(work.SubRepricing) > 0 {
		coefIdx := 1.0
		if deal.SubCoeffIndex != nil {
			coefIdx = *deal.SubCoeffIndex
		}
		filledSub, err := fillScenarioFloatRepricing(
			base.SubRepricing,
			work.SubRepricing,
			deal.SubFloatIndicator,
			*deal.SubInterestRate,
			coefIdx,
			deal.SubCapLimitInterestRate,
			deal.SubFloorLimitInterestRate,
			ctx.SubIndicatorLag,
			deal.ReportDate,
			ctx,
		)
		if err != nil {
			return Schedules{}, fmt.Errorf("sub_float_repricing: %w", err)
		}
		sched.SubRepricing = filledSub
	}

	return sched, nil
}

func hasFutureRepricing(items []ScheduleItem) bool {
	for i := range items {
		if items[i].Value == futureRepricingMarker {
			return true
		}
	}
	return false
}

func fillScenarioFloatRepricing(
	base []ScheduleItem,
	work []ScheduleItem,
	indicator string,
	margin float64,
	coefIdx float64,
	capRate *float64,
	floorRate *float64,
	lag parsedLag,
	reportDate time.Time,
	ctx flowContext,
) ([]ScheduleItem, error) {
	if ctx.Curve == nil {
		return nil, fmt.Errorf("curve is nil: required for future repricing")
	}

	for i := range base {
		if base[i].Value != futureRepricingMarker {
			continue
		}

		if !base[i].hasFwdPre {
			fixingStart := lag.Apply(base[i].Date)
			fixingEnd := indicatorTenorEnd(indicator, fixingStart)
			tau := YearFraction(fixingStart, fixingEnd, "ACT/365")
			if tau <= 0 {
				return nil, fmt.Errorf("failed to calculate forward rate for [%s .. %s]",
					fixingStart.Format("2006-01-02"), fixingEnd.Format("2006-01-02"))
			}
			base[i].fwdT1 = YearFraction(reportDate, fixingStart, "ACT/365")
			base[i].fwdT2 = YearFraction(reportDate, fixingEnd, "ACT/365")
			base[i].fwdInvTau = 1.0 / tau
			base[i].hasFwdPre = true
		}

		df1 := 1.0
		if base[i].fwdT1 > 0 {
			var err error
			df1, err = ctx.Curve.GetDiscountFactor(base[i].fwdT1)
			if err != nil || df1 <= 0 {
				return nil, fmt.Errorf("failed to get df1 at t=%v", base[i].fwdT1)
			}
		}

		df2, err := ctx.Curve.GetDiscountFactor(base[i].fwdT2)
		if err != nil || df2 <= 0 {
			return nil, fmt.Errorf("failed to get df2 at t=%v", base[i].fwdT2)
		}

		fwd := math.Exp(math.Log(df1/df2)*base[i].fwdInvTau) - 1.0
		raw := margin + fwd*coefIdx
		work[i].Value = clampRate(raw, capRate, floorRate)
	}
	return work, nil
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
		if !item.Date.After(start) {
			prev = item
			continue
		}

		if len(dates) == 0 {
			if item.Date.Equal(start) {
				if !isRepricing {
					item.Value = -1
				}
				dates = append(dates, item)
				prev = item
				continue
			}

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
		return []ScheduleItem{{Date: deal.DealDate, Value: -1}, {Date: deal.MaturityDate, Value: 0, IsClose: true}}, "ENDDATE", nil
	}

	anchorDay, hasAnchor := getAnchor(deal.RegularPayDayNum, deal.RegularPayStart)
	//RegularPayStart если этого нет, то просто считаю, что правило не задано
	if deal.RegularPayPeriod != "" && hasAnchor && deal.RegularPayStart != nil {
		if deal.RegularPayPeriod == "ENDDATE" {
			return []ScheduleItem{{Date: *deal.RegularPayStart, Value: -1}, {Date: deal.MaturityDate, Value: 0, IsClose: true}}, "ENDDATE", nil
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
			return []ScheduleItem{{Date: *deal.InterestPayStart, Value: -1}, {Date: deal.MaturityDate, Value: 0}}, "ENDDATE", nil
		}
		dates, err := buildSchedule(*deal.InterestPayStart, deal.MaturityDate, ctx.StartDate, deal.InterestPayPeriod, anchorDay)
		if err != nil {
			return nil, "", fmt.Errorf("interest_payment: %w", err)
		}
		if !dates[len(dates)-1].Date.Equal(deal.MaturityDate) {
			dates = append(dates, ScheduleItem{Date: deal.MaturityDate, Value: 0})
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

func buildBaseFloatRepricing(deal Deal, ctx flowContext, start time.Time) ([]ScheduleItem, string, error) {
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
					raw := deal.InterestRate + *deal.BaseIndicatorRate
					dates[i].Value = clampRate(raw, deal.CapLimitInterestRate, deal.FloorLimitInterestRate)
					continue
				}
			}
			if i == 0 && dates[i].Value == -1 {
				continue
			}

			endDt := nextRepricingEndDate(dates, i, "", 0, deal.MaturityDate)
			dates[i].EndDate = endDt
			fixingStart := ctx.IndicatorLag.Apply(dates[i].Date)

			if fixingStart.After(deal.ReportDate) {
				dates[i].Value = futureRepricingMarker
				continue
			}

			if ctx.Indices == nil {
				return nil, "", fmt.Errorf("float_repricing: historical index series is nil for date %s", fixingStart.Format("2006-01-02"))
			}
			idx, ok := ctx.Indices.rateAt(fixingStart)
			if !ok {
				return nil, "", fmt.Errorf("float_repricing: historical index rate not found for date %s", fixingStart.Format("2006-01-02"))
			}
			raw := deal.InterestRate + idx
			dates[i].Value = clampRate(raw, deal.CapLimitInterestRate, deal.FloorLimitInterestRate)
		}

		return dates, "", nil
	}
	
	repStart := deal.RepricingRuleStart
	repPeriod := deal.RepricingRulePeriod
	repDayNum := deal.RepricingRuleDayNum

	if repPeriod == "" || repStart == nil {
		if deal.InterestPayPeriod != "" && deal.InterestPayStart != nil {
			repStart = deal.InterestPayStart
			repPeriod = deal.InterestPayPeriod
			repDayNum = deal.InterestPayDayNum
		} else if deal.RegularPayPeriod != "" && deal.RegularPayStart != nil {
			repStart = deal.RegularPayStart
			repPeriod = deal.RegularPayPeriod
			repDayNum = deal.RegularPayDayNum
		}
	}

	anchorDay, hasAnchor := getAnchor(repDayNum, repStart)
	if repPeriod != "" && repPeriod != "ENDDATE" && hasAnchor && repStart != nil {
		dates, err := buildSchedule(*repStart, deal.MaturityDate, start, repPeriod, anchorDay)
		if err != nil {
			return nil, "", fmt.Errorf("float_repricing: %w", err)
		}

		if len(dates) > 1 && dates[len(dates)-1].Date.Equal(deal.MaturityDate) {
			dates = dates[:len(dates)-1]
		}

		if dates[0].Date.After(deal.ReportDate) {
			dates[0].Value = 0
			dates = append([]ScheduleItem{{Date: deal.ReportDate, Value: -1}}, dates...)
		}

		for i := range dates {
			if i == 0 && dates[i].Value == -1 {
				continue
			}
			if deal.BaseIndicatorRate != nil && *deal.BaseIndicatorRate != 0 {
				if !dates[i].Date.After(deal.ReportDate) && (len(dates) == 1 || (i != len(dates)-1 && dates[i+1].Date.After(deal.ReportDate))) {
					raw := deal.InterestRate + *deal.BaseIndicatorRate
					dates[i].Value = clampRate(raw, deal.CapLimitInterestRate, deal.FloorLimitInterestRate)
					continue
				}
			}

			endDt := nextRepricingEndDate(dates, i, repPeriod, anchorDay, deal.MaturityDate)
			dates[i].EndDate = endDt
			fixingStart := ctx.IndicatorLag.Apply(dates[i].Date)

			if fixingStart.After(deal.ReportDate) {
				dates[i].Value = futureRepricingMarker
				continue
			}

			if ctx.Indices == nil {
				return nil, "", fmt.Errorf("float_repricing: historical index series is nil for date %s", fixingStart.Format("2006-01-02"))
			}
			idx, ok := ctx.Indices.rateAt(fixingStart)
			if !ok {
				return nil, "", fmt.Errorf("float_repricing: historical index rate not found for date %s", fixingStart.Format("2006-01-02"))
			}
			raw := deal.InterestRate + idx
			dates[i].Value = clampRate(raw, deal.CapLimitInterestRate, deal.FloorLimitInterestRate)
		}

		return dates, repPeriod, nil
	}

	dates := []ScheduleItem{{Date: start, EndDate: deal.MaturityDate, Value: 0}}

	if deal.BaseIndicatorRate != nil {
		raw := deal.InterestRate + *deal.BaseIndicatorRate
		dates[0].Value = clampRate(raw, deal.CapLimitInterestRate, deal.FloorLimitInterestRate)
		return dates, "", nil
	}

	fixingStart := ctx.IndicatorLag.Apply(dates[0].Date)
	if fixingStart.After(deal.ReportDate) {
		dates[0].Value = futureRepricingMarker
		return dates, "", nil
	}

	if ctx.Indices == nil {
		return nil, "", fmt.Errorf("float_repricing: historical index series is nil for date %s", fixingStart.Format("2006-01-02"))
	}
	idx, ok := ctx.Indices.rateAt(fixingStart)
	if !ok {
		return nil, "", fmt.Errorf("float_repricing: historical index rate not found for date %s", fixingStart.Format("2006-01-02"))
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
			return []ScheduleItem{{Date: *deal.SubPaymentRuleStartDttm, Value: -1}, {Date: deal.MaturityDate, Value: 0}}, "ENDDATE", nil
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

	if deal.SubRateTypeCd != "" {
		return []ScheduleItem{{Date: deal.DealDate, Value: -1}, {Date: deal.MaturityDate, Value: 0}}, "ENDDATE", nil
	}

	return nil, "", nil
}

func buildBaseSubFloatRepricing(deal Deal, ctx flowContext, start time.Time) ([]ScheduleItem, string, error) {
	if deal.SubInterestRate == nil {
		return nil, "", fmt.Errorf("sub_float_repricing: no SubInterestRate")
	}
	anchorDay, hasAnchor := getAnchor(deal.SubRepricingRuleDayNum, deal.SubRepricingRuleStartDttm)
	if deal.SubRepricingRulePeriodCd != "" && deal.SubRepricingRulePeriodCd != "ENDDATE" && hasAnchor && deal.SubRepricingRuleStartDttm != nil {
		dates, err := buildSchedule(*deal.SubRepricingRuleStartDttm, deal.MaturityDate, start, deal.SubRepricingRulePeriodCd, anchorDay)
		if err != nil {
			return nil, "", fmt.Errorf("sub_float_repricing: %w", err)
		}

		if dates[0].Date.After(start) {
			if ctx.SubRepricingFirstEventFlg {
				dates[0].Value = 0
			}
			dates = append([]ScheduleItem{{Date: start, Value: -1}}, dates...)
		} else if ctx.SubRepricingFirstEventFlg && !dates[0].Date.Before(start) {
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
			dates[i].EndDate = endDt
			fixingStart := ctx.SubIndicatorLag.Apply(dates[i].Date)

			if fixingStart.After(deal.ReportDate) {
				dates[i].Value = futureRepricingMarker
				continue
			}

			if ctx.SubIndices == nil {
				return nil, "", fmt.Errorf("sub_float_repricing: historical index series is nil for date %s", fixingStart.Format("2006-01-02"))
			}
			idx, ok := ctx.SubIndices.rateAt(fixingStart)
			if !ok {
				return nil, "", fmt.Errorf("sub_float_repricing: historical index rate not found for date %s", fixingStart.Format("2006-01-02"))
			}
			raw := *deal.SubInterestRate + idx*coefIdx
			dates[i].Value = clampRate(raw, deal.SubCapLimitInterestRate, deal.SubFloorLimitInterestRate)
		}

		return dates, deal.SubRepricingRulePeriodCd, nil
	}

	dates := []ScheduleItem{{Date: start, EndDate: deal.MaturityDate, Value: 0}}

	coefIdx := 1.0
	if deal.SubCoeffIndex != nil {
		coefIdx = *deal.SubCoeffIndex
	}

	fixingStart := ctx.SubIndicatorLag.Apply(dates[0].Date)
	if fixingStart.After(deal.ReportDate) {
		dates[0].Value = futureRepricingMarker
		return dates, "", nil
	}

	if ctx.SubIndices == nil {
		return nil, "", fmt.Errorf("sub_float_repricing: historical index series is nil for date %s", fixingStart.Format("2006-01-02"))
	}
	idx, ok := ctx.SubIndices.rateAt(fixingStart)
	if !ok {
		return nil, "", fmt.Errorf("sub_float_repricing: historical index rate not found for date %s", fixingStart.Format("2006-01-02"))
	}
	raw := *deal.SubInterestRate + idx*coefIdx
	dates[0].Value = clampRate(raw, deal.SubCapLimitInterestRate, deal.SubFloorLimitInterestRate)

	return dates, "", nil
}
