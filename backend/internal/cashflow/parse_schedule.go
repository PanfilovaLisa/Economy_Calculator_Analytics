package cashflow

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// из расписания тела делает расписание для процентов
func principalToInterest(principal []ScheduleItem) []ScheduleItem {
	if principal == nil {
		return nil
	}

	interest := make([]ScheduleItem, 0, len(principal))
	prev := time.Time{}
	for _, item := range principal {
		if prev != item.Date {
			interest = append(interest, ScheduleItem{Date: item.Date, Value: 0})
			prev = item.Date
		}
	}
	return interest
}

func nextField(s string) (field, rest string, ok bool) {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		i++
	}
	if i >= len(s) {
		return "", "", false
	}
	j := i
	for j < len(s) && s[j] != ' ' && s[j] != '\t' && s[j] != '\n' && s[j] != '\r' {
		j++
	}
	return s[i:j], s[j:], true
}

// парсит principal_payment: "2022-12-31,250000 2023-01-31,250000"
// и парсит repricing_dttm_rate_schedule_fixed: "2022-08-31,0.09"
// и сортирует
func parseManualSchedule(s string) ([]ScheduleItem, error) {
	if s == "" {
		return nil, nil
	}
	list := make([]ScheduleItem, 0, len(s)/16+1)
	rest := s
	for {
		var tok string
		var ok bool
		tok, rest, ok = nextField(rest)
		if !ok {
			break
		}
		dateStr, amtStr, found := strings.Cut(tok, ",")
		if !found {
			return nil, fmt.Errorf("token %q: expected 'date,amount'", tok)
		}
		dt, err := parseDate(strings.TrimSpace(dateStr))
		if err != nil {
			return nil, fmt.Errorf("token %q: date: %w", tok, err)
		}
		amt, err := strconv.ParseFloat(strings.TrimSpace(amtStr), 64)
		if err != nil {
			return nil, fmt.Errorf("token %q: amount: %w", tok, err)
		}
		list = append(list, ScheduleItem{Date: dt, Value: amt})
	}
	if len(list) == 0 {
		return nil, nil
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].Date.Before(list[j].Date)
	})
	return list, nil
}

// парсит interest_payment / repricing_dttm_schedule и сортирует
// "2022-09-30 2022-10-31 2022-11-30".
func parseManualDates(s string) ([]ScheduleItem, error) {
	if s == "" {
		return nil, nil
	}
	list := make([]ScheduleItem, 0, len(s)/10+1)
	rest := s
	for {
		var tok string
		var ok bool
		tok, rest, ok = nextField(rest)
		if !ok {
			break
		}
		dt, err := parseDate(tok)
		if err != nil {
			return nil, fmt.Errorf("token %q: date: %w", tok, err)
		}
		list = append(list, ScheduleItem{Date: dt, Value: 0})
	}
	if len(list) == 0 {
		return nil, nil
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].Date.Before(list[j].Date)
	})
	return list, nil
}

// парсит дату в одном из поддерживаемых форматов:
// 2006-01-02 или 02.01.2006. Если не подошёл ни один — ошибка
func parseDate(s string) (time.Time, error) {
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t, nil
	}
	return time.Parse("02.01.2006", s)
}

func getAnchor(dayNum *int, start *time.Time) (int, bool) {
	if dayNum != nil {
		if *dayNum > 0 {
			return *dayNum, true
		}
		if *dayNum == -1 {
			return -1, true
		}
	}
	if start != nil {
		return start.Day(), true
	}
	return 0, false
}

type parsedPeriod struct {
	Unit byte // 'D', 'M', 'Y', 'E' (ENDDATE) или 0 (пустой)
	Step int
}

func parsePeriod(period string) (parsedPeriod, error) {
	if period == "" {
		return parsedPeriod{Unit: 0}, nil
	}
	if period == "ENDDATE" {
		return parsedPeriod{Unit: 'E'}, nil
	}
	if len(period) < 2 {
		return parsedPeriod{}, fmt.Errorf("unknown period %q", period)
	}

	unit := period[len(period)-1]
	if unit != 'D' && unit != 'M' && unit != 'Y' {
		return parsedPeriod{}, fmt.Errorf("unknown period %q", period)
	}

	n, err := strconv.Atoi(period[:len(period)-1])
	if err != nil || n <= 0 {
		return parsedPeriod{}, fmt.Errorf("unknown period %q", period)
	}

	return parsedPeriod{Unit: unit, Step: n}, nil
}

func (p parsedPeriod) periodsPerYear() float64 {
	switch p.Unit {
	case 'D':
		return 365.0 / float64(p.Step)
	case 'M':
		return 12.0 / float64(p.Step)
	case 'Y':
		return 1.0 / float64(p.Step)
	default:
		return 0
	}
}

func (p parsedPeriod) estimateCap(start, maturity time.Time) int {
	if p.Unit == 0 || p.Unit == 'E' || !maturity.After(start) {
		return 2
	}
	days := int(maturity.Sub(start).Hours() / 24)
	if days <= 0 {
		return 2
	}

	var periodDays int
	switch p.Unit {
	case 'D':
		periodDays = p.Step
	case 'M':
		periodDays = p.Step * 30
	case 'Y':
		periodDays = p.Step * 365
	}

	capEst := days/periodDays + 3
	if capEst < 4 {
		return 4
	}
	return capEst
}

// оценивает примерное число элементов графика между start и maturity
func estimateSchedulesCap(s Schedules, bm string, skipRepricing bool) int {
    lenScheds := len(s.Principal) + len(s.Interest) + len(s.SubInterest)
    if !skipRepricing {
        lenScheds += len(s.Repricing) + len(s.FixedSteps) + len(s.SubRepricing)
    }
    if bm != "" {
        lenScheds += len(s.Principal)
    }
    return lenScheds + 10
}

type parsedLag struct {
	IsNegative bool
	Unit byte 
	Step int
}

func (l parsedLag) Signed(s int) int {
	if l.IsNegative {
		return -s
	}
	return s
}

func (l parsedLag) Apply(t time.Time) time.Time {
	if l.Unit == 0 || l.Step == 0 {
		return t
	}
	step := l.Signed(l.Step)
	switch l.Unit {
	case 'D':
		return t.AddDate(0, 0, step)
	case 'M':
		return addMonths(t, step)
	case 'Y':
		return addYears(t, step)
	default:
		return t
	}
}

func parseLag(lag string) (parsedLag, error) {
	if lag == "" {
		return parsedLag{Unit: 0}, nil
	}
	if len(lag) < 2 {
		return parsedLag{}, fmt.Errorf("unknown lag %q", lag)
	}

	unit := lag[len(lag)-1]
	if unit != 'D' && unit != 'M' && unit != 'Y' {
		return parsedLag{}, fmt.Errorf("unknown lag %q", lag)
	}

	n, err := strconv.Atoi(lag[:len(lag)-1])
	if err != nil {
		return parsedLag{}, fmt.Errorf("unknown lag %q", lag)
	}

	if n == 0 {
		return parsedLag{Unit: 0}, nil
	}
	if n < 0 {
		return parsedLag{IsNegative: true, Unit: unit, Step: n * (-1)}, nil
	}

	return parsedLag{IsNegative: false, Unit: unit, Step: n}, nil
}