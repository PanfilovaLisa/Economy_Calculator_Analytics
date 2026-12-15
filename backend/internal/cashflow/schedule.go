package cashflow

import (
	"fmt"
	"time"
)

// есть два способа что делать если period > 1М и startPayRule.Day() < anchorDay:
// 1) первый платеж anchorDay в том же месяце (первый период короткий)
// 2) первый платеж startPayRule + period в этом месяце в anchorDay (первый период длинный) <- делаем это
func buildSchedule(startPayRule, maturity, start time.Time, period string, anchorDay int) ([]ScheduleItem, error) {
	p, err := parsePeriod(period)
	if err != nil {
		return nil, fmt.Errorf("buildSchedule: %w", err)
	}

	dates := make([]ScheduleItem, 0, p.estimateCap(start, maturity))

	// Прокручиваем cur до последней даты платежа <= start,
	// чтобы dates[0] была именно предыдущей датой перед start (а не startPayRule).
	cur := startPayRule
	for {
		next := nextDate(cur, p, anchorDay)
		if next == cur || next.After(start) {
			break
		}
		cur = next
	}

	dates = append(dates, ScheduleItem{Date: cur, Value: -1})

	for {
		next := nextDate(cur, p, anchorDay)
		if next == cur {
			break
		}
		if next.After(maturity) {
			break
		}
		if next.Before(start) {
			cur = next
			continue
		}
		dates = append(dates, ScheduleItem{Date: next, Value: 0})
		cur = next
	}

	return dates, nil
}

// следующая дата после cur по period: "1M", "45D", "1Y"
// ENDDATE возвращаем cur
// anchorDay: >0 - фиксированный день месяца; -1 - последний день месяца; 0 - без фиксации
func nextDate(cur time.Time, p parsedPeriod, anchorDay int) time.Time {
	if p.Unit == 'E' || p.Unit == 0 {
		return cur
	}

	var next time.Time
	switch p.Unit {
	case 'D':
		return cur.AddDate(0, 0, p.Step)
	case 'M':
		next = addMonths(cur, p.Step)
	case 'Y':
		next = addYears(cur, p.Step)
	}

	if anchorDay == -1 {
		return time.Date(next.Year(), next.Month()+1, 0, 0, 0, 0, 0, next.Location())
	}
	if anchorDay > 0 {
		lastDay := time.Date(next.Year(), next.Month()+1, 0, 0, 0, 0, 0, next.Location()).Day()
		d := anchorDay
		if d > lastDay {
			d = lastDay
		}
		return time.Date(next.Year(), next.Month(), d, 0, 0, 0, 0, next.Location())
	}

	return next
}

// прибавление месяцев с клампингом дня (31 в феврале => 28/29)
func addMonths(t time.Time, months int) time.Time {
	year, month, day := t.Date()
	totalMonths := year*12 + int(month-1) + months
	newYear := totalMonths / 12
	nm := totalMonths%12 + 1
	if totalMonths < 0 && totalMonths%12 != 0 {
		newYear--
		nm += 12
	}
	lastDay := time.Date(newYear, time.Month(nm)+1, 0, 0, 0, 0, 0, t.Location()).Day()
	if day > lastDay {
		day = lastDay
	}
	return time.Date(newYear, time.Month(nm), day, 0, 0, 0, 0, t.Location())
}

// прибавление лет с клампингом дня (29.02 в невисокосный -> 28.02)
func addYears(t time.Time, years int) time.Time {
	return addMonths(t, years*12)
}

func nextRepricingEndDate(dates []ScheduleItem, idx int, period string, anchorDay int, maturity time.Time) time.Time {
	if idx+1 < len(dates) {
		return dates[idx+1].Date
	}

	if p, err := parsePeriod(period); err == nil && p.Unit != 0 && p.Unit != 'E' {
		next := nextDate(dates[idx].Date, p, anchorDay)
		if next.After(dates[idx].Date) && next.Before(maturity) {
			return next
		}
	}

	return maturity
}