package cashflow

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

//есть два способа что делать если period > 1М и startPayRule.Day() < anchorDay: 
// 1) первый платеж anchorDay в том же месяце (первый период короткий)
// 2) первый платеж startPayRule + period в этом месяце в anchorDay (первый период длинный) <- делаем это
func buildSchedule(startPayRule, maturity, start time.Time, period string, anchorDay int) ([]scheduleItem, error) {
	var dates []scheduleItem

	cur := startPayRule
	for {
		next, err := nextDate(cur, period, anchorDay)
		if err != nil {
			return nil, fmt.Errorf("buildShedule: %w", err)
		} else if (next == cur) {
			dates = append(dates, scheduleItem{Date: cur, Value: -1})
			break
		}

		if next.After(maturity) {
			if (len(dates) == 0) {
				dates = append(dates, scheduleItem{Date: cur, Value: -1})
			}
			break
		}
		if (!next.Before(start)) {
			if len(dates) == 0 {
				dates = append(dates, scheduleItem{Date: cur, Value: -1})
			}
			dates = append(dates, scheduleItem{Date: next, Value: 0}) //добавляем только будущие даты
		}
		cur = next
	}
	//maturity не нужно добавлять, он добавляется в функциях только там где нужно
	return dates, nil
}

//следующая дата после cur по period: "1M", "45D", "1Y"
//ENDDATE возвращаем cur
//anchorDay: >0 - фиксированный день месяца; -1 - последний день месяца; 0 - без фиксации
func nextDate(cur time.Time, period string, anchorDay int) (time.Time, error) {
	if period == "ENDDATE" {
		return cur, nil
	}

	var next time.Time
	switch {
	case strings.HasSuffix(period, "D"):
		n, _ := strconv.Atoi(strings.TrimSuffix(period, "D")) // strconv.Atoi("") => 0, err
		if n <= 0 {
			return time.Time{}, fmt.Errorf("unknown period %q", period)
		}
		next = cur.AddDate(0, 0, n)
		return next, nil //anchorDay игнорируется, потому что день - это день, а не день месяца
	case strings.HasSuffix(period, "M"):
		n, _ := strconv.Atoi(strings.TrimSuffix(period, "M"))
		if n <= 0 {
			return time.Time{}, fmt.Errorf("unknown period %q", period)
		}
		next = addMonths(cur, n)
	case strings.HasSuffix(period, "Y"):
		n, _ := strconv.Atoi(strings.TrimSuffix(period, "Y"))
		if n <= 0 {
			return time.Time{}, fmt.Errorf("unknown period %q", period)
		}
		next = addYears(cur, n)
	default:
		return time.Time{}, fmt.Errorf("unknown period %q", period)
	}

	if anchorDay == -1 {
		//последний день, делаем +1,тк 0 день месяца это день перед этим месяцем
		return time.Date(next.Year(), next.Month()+1, 0, 0, 0, 0, 0, next.Location()), nil
	}
	if anchorDay > 0 {
		lastDay := time.Date(next.Year(), next.Month()+1, 0, 0, 0, 0, 0, next.Location()).Day()
		d := anchorDay
		if d > lastDay {
			d = lastDay
		}
		return time.Date(next.Year(), next.Month(), d, 0, 0, 0, 0, next.Location()), nil
	}

	return next, nil
}

//прибавление месяцев с клампингом дня (31 в феврале => 28/29)
//months >= 0
func addMonths(t time.Time, months int) time.Time {
	year, month, day := t.Date()
	newMonth := month + time.Month(months) //type Month int - от 1 до 12
	newYear := year + (int(newMonth)-1)/12
	nm := (int(newMonth)-1)%12 + 1
	lastDay := time.Date(newYear, time.Month(nm)+1, 0, 0, 0, 0, 0, t.Location()).Day()
	if day > lastDay {
		day = lastDay
	}
	return time.Date(newYear, time.Month(nm), day, 0, 0, 0, 0, t.Location())
}

//прибавление лет с клампингом дня (29.02 в невисокосный -> 28.02)
func addYears(t time.Time, years int) time.Time {
	return addMonths(t, years*12)
}

//определяет дату окончания периода репрайсинга для расчёта форвардной ставки
func nextRepricingEndDate(dates []scheduleItem, idx int, period string, anchorDay int, maturity time.Time) time.Time {
	if idx+1 < len(dates) {
		return dates[idx+1].Date
	}
	
	if period != "" && period != "ENDDATE" {
		if next, err := nextDate(dates[idx].Date, period, anchorDay); err == nil && next.After(dates[idx].Date) {
			if next.Before(maturity) {
				return next
			}
		}
	}
	
	return maturity
}

// возвращает значение базового индекса на дату repricingDate:
// - для <= ReportDate берёт из истории (series)
// - для > ReportDate считает форвардную ставку из ctx.Curve (если кривая nil, ошибка)
func resolveFloatIndexRate(
	repricingDate time.Time,
	endDate time.Time,
	deal Deal,
	ctx flowContext,
	series *indexSeries,
) (float64, error) {
	if !repricingDate.After(deal.ReportDate) {
		if series == nil {
			return 0, fmt.Errorf("historical index series is nil for date %s", repricingDate.Format("2006-01-02"))
		}
		rate, ok := series.rateAt(repricingDate)
		if !ok {
			return 0, fmt.Errorf("historical index rate not found for date %s", repricingDate.Format("2006-01-02"))
		}
		return rate, nil
	}

	if ctx.Curve == nil {
		return 0, fmt.Errorf("curve is nil: required for future repricing on %s", repricingDate.Format("2006-01-02"))
	}

	fwd, ok := forwardRateFromCurve(ctx.Curve, deal.ReportDate, repricingDate, endDate, ctx.DayConvention)
	if !ok {
		return 0, fmt.Errorf("failed to calculate forward rate for [%s .. %s]",
			repricingDate.Format("2006-01-02"), endDate.Format("2006-01-02"))
	}

	return fwd, nil
}