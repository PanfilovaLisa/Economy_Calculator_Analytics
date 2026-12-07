package cashflow

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

func roundMoney(x float64) float64 {
	return math.Round(x*100) / 100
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

// применяет cap/floor к ставке
func clampRate(rate float64, capLimit, floorLimit *float64) float64 {
	if capLimit != nil && rate > *capLimit {
		rate = *capLimit
	}
	if floorLimit != nil && rate < *floorLimit {
		rate = *floorLimit
	}
	return rate
}

func periodsPerYear(period string) (float64, error) {
	if period == "ENDDATE" {
		return 0, nil
	}

	switch {
	case strings.HasSuffix(period, "D"):
		n, _ := strconv.Atoi(strings.TrimSuffix(period, "D"))
		if n <= 0 {
			return 0, fmt.Errorf("unknown period %q", period)
		}
		return 365.0 / float64(n), nil
	case strings.HasSuffix(period, "M"):
		n, _ := strconv.Atoi(strings.TrimSuffix(period, "M"))
		if n <= 0 {
			return 0, fmt.Errorf("unknown period %q", period)
		}
		return 12.0 / float64(n), nil
	case strings.HasSuffix(period, "Y"):
		n, _ := strconv.Atoi(strings.TrimSuffix(period, "Y"))
		if n <= 0 {
			return 0, fmt.Errorf("unknown period %q", period)
		}
		return 1.0 / float64(n), nil
	default:
		if period == "" {
			return 0, nil
		}
		return 0, fmt.Errorf("unknown period %q", period)
	}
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
	if start.Location() == time.UTC && end.Location() == time.UTC {
		const secPerDay = 86400
		d1 := int(start.Unix() / secPerDay)
		d2 := int(end.Unix() / secPerDay)
		if d2 <= d1 {
			return 0
		}
		ys := start.Year()
		ye := end.Year()
		if ys == ye {
			div := 365.0
			if isLeapYear(ys) {
				div = 366.0
			}
			return float64(d2-d1) / div
		}
	}

	ys, ms, ds := start.Date()
	ye, me, de := end.Date()

	if ys == ye {
		div := 365.0
		if isLeapYear(ys) {
			div = 366.0
		}
		return float64(civilDays(ye, me, de)-civilDays(ys, ms, ds)) / div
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
