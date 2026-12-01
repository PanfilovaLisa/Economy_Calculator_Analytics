package cashflow

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

var requiredDealCols = []string{
	"report_dttm", "deal_id", "currency_id", "current_principal_amt",
}

func StreamDeals(ctx context.Context, r io.Reader, out chan<- Deal, maxRowErrs int) (rowErrs []error, err error) {
	br := bufio.NewReaderSize(r, 1024*1024) // 1 MB

	headerLine, err := br.ReadString('\n')
	if err != nil && err != io.EOF {
		return nil, fmt.Errorf("read header: %w", err)
	}
	headerLine = strings.TrimRight(headerLine, "\r\n")
	headers := strings.Split(headerLine, ";")
	col := make(map[string]int, len(headers))
	for i, h := range headers {
		col[strings.TrimSpace(h)] = i
	}
	for _, req := range requiredDealCols {
		if _, ok := col[req]; !ok {
			return nil, fmt.Errorf("missing required column %q", req)
		}
	}

	lineNum := 1
	for {
		lineNum++
		select {
		case <-ctx.Done():
			return rowErrs, ctx.Err()
		default:
		}

		line, err := br.ReadString('\n')
		if err == io.EOF {
			if line == "" {
				break
			}
		} else if err != nil {
			return rowErrs, fmt.Errorf("read line %d: %w", lineNum, err)
		}

		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}

		rec := splitBySemicolon(line)

		if len(rec) != len(headers) {
			if len(rowErrs) < maxRowErrs {
				rowErrs = append(rowErrs, fmt.Errorf("line %d: field count %d != %d", lineNum, len(rec), len(headers)))
			}
			continue
		}

		d := dealFromRecord(rec, col)

		select {
		case out <- d:
		case <-ctx.Done():
			return rowErrs, ctx.Err()
		}

		if err == io.EOF {
			break
		}
	}
	return rowErrs, nil
}

func splitBySemicolon(s string) []string {
	res := make([]string, 0, 48)
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ';' {
			res = append(res, s[start:i])
			start = i + 1
		}
	}
	res = append(res, s[start:])
	return res
}

func ReadDeals(r io.Reader) ([]Deal, error) {
	ctx := context.Background()
	ch := make(chan Deal, 256)
	var deals []Deal
	done := make(chan struct{})
	go func() {
		defer close(done)
		for d := range ch {
			deals = append(deals, d)
		}
	}()

	rowErrs, err := StreamDeals(ctx, r, ch, 1000)
	close(ch)
	<-done

	_ = rowErrs
	return deals, err
}

func dealFromRecord(rec []string, col map[string]int) Deal {
	get := func(name string) string {
		if i, ok := col[name]; ok && i < len(rec) {
			return rec[i]
		}
		return ""
	}

	return Deal{
		ReportDate:    parseTime(get("report_dttm")),
		Discriminator: parseCode(get("discriminator")),
		DealID:        parseInt(get("deal_id")),
		Currency:      parseString(get("currency_id")),

		StartPrincipalAmt:   parseFloatPtr(get("start_principal_amt")),
		CurrentPrincipalAmt: parseFloat(get("current_principal_amt")),

		DealDate:     parseTime(get("deal_dttm")),
		MaturityDate: parseTime(get("maturity_dttm")),
		DealReportDt: parseTime(get("deal_report_dttm")),

		RateType:          parseCode(get("rate_type_cd")),
		InterestRate:      parseFloat(get("interest_rate")),
		BaseIndicator:     parseString(get("base_indicator")),
		BaseIndicatorRate: parseFloatPtr(get("base_indicator_rate")),
		DayConvention:     parseString(get("day_convention_cd")),
		AccruedInterest:   parseFloatPtr(get("accrued_interest")),

		InterestPayStart:  parseTimePtr(get("interest_payment_rule_start_dttm")),
		InterestPayPeriod: parseString(get("interest_payment_rule_period_cd")),
		InterestPayDayNum: parseIntPtr(get("interest_payment_rule_day_num")),

		RegularPayStart:  parseTimePtr(get("regular_payment_rule_start_dttm")),
		RegularPayPeriod: parseString(get("regular_payment_rule_period_cd")),
		RegularPayDayNum: parseIntPtr(get("regular_payment_rule_day_num")),

		RepricingRuleStart:  parseTimePtr(get("repricing_rule_start_dttm")),
		RepricingRulePeriod: parseString(get("repricing_rule_period_cd")),
		RepricingRuleDayNum: parseIntPtr(get("repricing_rule_day_num")),
		RepricingDttmFloat:  parseString(get("repricing_dttm_schedule")),
		RepricingRateFloat:  parseString(get("repricing_dttm_rate_schedule")),
		RepricingRateFixed:  parseString(get("repricing_dttm_rate_schedule_fixed")),

		Product:         parseString(get("product")),
		BehaviorModelCd: parseString(get("behavior_model_cd")),

		ManualInterestPayment:  parseString(get("interest_payment")),
		ManualPrincipalPayment: parseString(get("principal_payment")),

		CapLimitInterestRate:   parseFloatPtr(get("cap_limit_interest_rate")),
		FloorLimitInterestRate: parseFloatPtr(get("floor_limit_interest_rate")),

		SubRateTypeCd:             parseString(get("sub_rate_type_cd")),
		SubInterestRate:           parseFloatPtr(get("sub_interest_rate")),
		SubFloatIndicator:         parseString(get("sub_float_indicator")),
		SubPaymentRulePeriodCd:    parseString(get("sub_payment_rule_period_cd")),
		SubPaymentRuleDayNum:      parseIntPtr(get("sub_payment_rule_day_num")),
		SubPaymentRuleStartDttm:   parseTimePtr(get("sub_payment_rule_start_dttm")),
		SubRepricingRuleStartDttm: parseTimePtr(get("sub_repricing_rule_start_dttm")),
		SubRepricingRulePeriodCd:  parseString(get("sub_repricing_rule_period_cd")),
		SubRepricingRuleDayNum:    parseIntPtr(get("sub_repricing_rule_day_num")),
		SubCapLimitInterestRate:   parseFloatPtr(get("sub_cap_limit_interest_rate")),
		SubFloorLimitInterestRate: parseFloatPtr(get("sub_floor_limit_interest_rate")),
		SubCoeffIndex:             parseFloatPtr(get("sub_coeff_index")),
		SubRepricingFirstEventFlg: parseIntPtr(get("sub_repricing_rule_first_event_flg")),

		IndicatorLagCd:    parseString(get("indicator_lag_cd")),
		SubIndicatorLagCd: parseString(get("sub_indicator_lag_cd")),
	}
}

func parseString(s string) string { return s }

func parseCode(s string) string { return strings.ToUpper(s) }

func parseTime(s string) time.Time {
	if len(s) < 10 {
		return time.Time{}
	}
	day, err1 := strconv.Atoi(s[0:2])
	month, err2 := strconv.Atoi(s[3:5])
	year, err3 := strconv.Atoi(s[6:10])
	if err1 != nil || err2 != nil || err3 != nil {
		return time.Time{}
	}
	return time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
}

func parseTimePtr(s string) *time.Time {
	if len(s) < 10 {
		return nil
	}
	t := parseTime(s)
	if t.IsZero() {
		return nil
	}
	return &t
}

func parseFloat(s string) float64 {
	if s == "" {
		return 0.0
	}
	if strings.IndexByte(s, ',') >= 0 {
		b := make([]byte, len(s))
		for i := 0; i < len(s); i++ {
			if s[i] == ',' {
				b[i] = '.'
			} else {
				b[i] = s[i]
			}
		}
		s = string(b)
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0.0
	}
	return f
}

func parseFloatPtr(s string) *float64 {
	if s == "" {
		return nil
	}
	f := parseFloat(s)
	return &f
}

func parseInt(s string) int {
	if s == "" {
		return 0
	}
	i, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return i
}

func parseIntPtr(s string) *int {
	if s == "" {
		return nil
	}
	i, err := strconv.Atoi(s)
	if err != nil {
		return nil
	}
	return &i
}