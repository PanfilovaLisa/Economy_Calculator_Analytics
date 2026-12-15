package cashflow

import (
	"math"
	"time"
)

func roundMoney(x float64) float64 {
	return math.Round(x*1000000) / 1000000
}

func roundRate(x float64) float64 {
	return math.Round(x*1000000000) / 1000000000
}

// полная ставка до cap/floor: маржа + индекс (только для FLOAT с индексом)
// Для FIXED просто interest_rate
func fullRate(interestRate float64, indicatorRate *float64, rateType string) float64 {
	if rateType == RateFloat && indicatorRate != nil {
		return interestRate + *indicatorRate
	}
	return interestRate
}

func clampRate(rate float64, capLimit, floorLimit *float64) float64 {
	if capLimit != nil && rate > *capLimit {
		rate = *capLimit
	}
	if floorLimit != nil && rate < *floorLimit {
		rate = *floorLimit
	}
	return rate
}

// переводит календарную дату (y, m, d) в порядковый номер дня (алгоритм Говарда Хиннанта)
func civilDays(y int, m time.Month, d int) int {
	month := int(m)
	if month <= 2 {
		y--
		month += 12
	}
	era := y / 400
	if y < 0 {
		era = (y - 399) / 400
	}
	yoe := y - era*400
	doy := (153*(month-3)+2)/5 + d - 1
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	return era*146097 + doe - 719468
}

func civilFromDays(days int) (year int, month time.Month, day int) {
	z := days + 719468
	era := z / 146097
	if z < 0 {
		era = (z - 146096) / 146097
	}
	doe := z - era*146097
	yoe := (doe - doe/1460 + doe/36524 - doe/146096) / 365
	y := yoe + era*400
	doy := doe - (365*yoe + yoe/4 - yoe/100)
	mp := (5*doy + 2) / 153
	d := doy - (153*mp+2)/5 + 1
	m := mp + 3
	if mp >= 10 {
		m = mp - 9
	}
	if m <= 2 {
		y++
	}
	return y, time.Month(m), d
}

func daysBetween(a, b time.Time) int {
	ya, ma, da := a.Date()
	yb, mb, db := b.Date()
	return civilDays(yb, mb, db) - civilDays(ya, ma, da)
}

// високосный год
func isLeapYear(y int) bool {
	return y%4 == 0 && (y%100 != 0 || y%400 == 0)
}
func daysInYear(y int) float64 {
	if isLeapYear(y) {
		return 366.0
	}
	return 365.0
}

// actActISDA вычисляет долю года по конвенции Actual/Actual (ISDA)
func actActISDA(start, end time.Time) float64 {
	ys, ms, ds := start.Date()
	ye, me, de := end.Date()

	d1 := civilDays(ys, ms, ds)
	d2 := civilDays(ye, me, de)
	if d2 <= d1 {
		return 0
	}

	if ys == ye {
		return float64(d2-d1) / daysInYear(ys)
	}

	firstYearDays := civilDays(ys, time.December, 31) - d1
	sum := float64(firstYearDays) / daysInYear(ys)

	sum += float64(ye - ys - 1)

	lastYearDays := d2 - civilDays(ye-1, time.December, 31)
	sum += float64(lastYearDays) / daysInYear(ye)

	return sum
}

// доля года между start и end по правилу convention
// ACT/365: days / 365
// ACT/ACT ISDA
// ACT/ACT (без ISDA) и неизвестное - ACT/ACT ISDA
func YearFraction(start, end time.Time, convention string) float64 {
	if !end.After(start) {
		return 0
	}

	switch convention {
	case "ACT/365":
		return float64(daysBetween(start, end)) / 365.0

	case "ACT/ACT ISDA":
		return actActISDA(start, end)

	default:
		return actActISDA(start, end)
	}
}
