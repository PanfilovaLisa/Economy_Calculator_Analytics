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
	if a.Location() == time.UTC && b.Location() == time.UTC {
		const secPerDay = 86400
		return int(b.Unix()/secPerDay - a.Unix()/secPerDay)
	}
	ya, ma, da := a.Date()
	yb, mb, db := b.Date()
	return civilDays(yb, mb, db) - civilDays(ya, ma, da)
}

// високосный год
func isLeapYear(y int) bool {
	return y%4 == 0 && (y%100 != 0 || y%400 == 0)
}

// доля года по ACT/ACT ISDA
func actActISDA(start, end time.Time) float64 {
	var d1, d2 int
	if start.Location() == time.UTC && end.Location() == time.UTC {
		const secPerDay = 86400
		d1 = int(start.Unix() / secPerDay)
		d2 = int(end.Unix() / secPerDay)
	} else {
		ya, ma, da := start.Date()
		yb, mb, db := end.Date()
		d1 = civilDays(ya, ma, da)
		d2 = civilDays(yb, mb, db)
	}
	if d2 <= d1 {
		return 0
	}

	ys, ms, ds := civilFromDays(d1)
	ye, me, de := civilFromDays(d2)

	if ys == ye {
		div := 365.0
		if isLeapYear(ys) {
			div = 366.0
		}
		return float64(d2-d1) / div
	}

	// Первый год: от start до 31.12 включительно
	div1 := 365.0
	if isLeapYear(ys) {
		div1 = 366.0
	}
	sum := float64(civilDays(ys, 12, 31)-civilDays(ys, ms, ds)+1) / div1

	sum += float64(ye - ys - 1)

	// Последний год: от 01.01 до end (невключительно)
	div2 := 365.0
	if isLeapYear(ye) {
		div2 = 366.0
	}
	sum += float64(civilDays(ye, me, de)-civilDays(ye, 1, 1)) / div2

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
