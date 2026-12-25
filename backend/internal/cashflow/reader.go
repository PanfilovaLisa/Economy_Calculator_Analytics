package cashflow

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"strconv"
	"time"
)

var requiredDealCols = []string{
	"report_dttm", "deal_id", "currency_id", "current_principal_amt",
}

func StreamDeals(ctx context.Context, r io.Reader, out chan<- Deal, maxRowErrs int) (rowErrs []error, err error) {
	br := bufio.NewReaderSize(r, 1024*1024) // 1 MB

	headerLine, err := br.ReadSlice('\n')
	if err != nil && err != io.EOF {
		return nil, fmt.Errorf("read header: %w", err)
	}
	headerLine = bytes.TrimRight(headerLine, "\r\n")
	headers := bytes.Split(headerLine, []byte{';'})
	col := make(map[string]int, len(headers))
	for i, h := range headers {
		col[string(bytes.TrimSpace(h))] = i
	}
	for _, req := range requiredDealCols {
		if _, ok := col[req]; !ok {
			return nil, fmt.Errorf("missing required column %q", req)
		}
	}

	rec := make([][]byte, 0, len(headers))

	lineNum := 1
	for {
		lineNum++
		select {
		case <-ctx.Done():
			return rowErrs, ctx.Err()
		default:
		}

		line, err := br.ReadSlice('\n')
		if err == io.EOF {
			if len(line) == 0 {
				break
			}
		} else if err != nil {
			return rowErrs, fmt.Errorf("read line %d: %w", lineNum, err)
		}

		line = bytes.TrimRight(line, "\r\n")
		if len(line) == 0 {
			continue
		}

		rec = splitBytesBySemicolon(rec, line)

		if len(rec) != len(headers) {
			if len(rowErrs) < maxRowErrs {
				rowErrs = append(rowErrs, fmt.Errorf("line %d: field count %d != %d", lineNum, len(rec), len(headers)))
			}
			continue
		}

		d := dealFromRecordBytes(rec, col)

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

func splitBytesBySemicolon(dst [][]byte, line []byte) [][]byte {
	dst = dst[:0]
	start := 0
	for i := 0; i < len(line); i++ {
		if line[i] == ';' {
			dst = append(dst, line[start:i])
			start = i + 1
		}
	}
	return append(dst, line[start:])
}

func dealFromRecordBytes(rec [][]byte, col map[string]int) Deal {
	get := func(name string) []byte {
		if i, ok := col[name]; ok && i < len(rec) {
			return rec[i]
		}
		return nil
	}

	return Deal{
		ReportDate:    parseTimeBytes(get("report_dttm")),
		Discriminator: parseCodeBytes(get("discriminator")),
		DealID:        parseIntBytes(get("deal_id")),
		Currency:      string(get("currency_id")),

		StartPrincipalAmt:   parseFloatPtrBytes(get("start_principal_amt")),
		CurrentPrincipalAmt: parseFloatBytes(get("current_principal_amt")),

		DealDate:     parseTimeBytes(get("deal_dttm")),
		MaturityDate: parseTimeBytes(get("maturity_dttm")),
		DealReportDt: parseTimeBytes(get("deal_report_dttm")),

		RateType:          parseCodeBytes(get("rate_type_cd")),
		InterestRate:      parseFloatBytes(get("interest_rate")),
		BaseIndicator:     string(get("base_indicator")),
		BaseIndicatorRate: parseFloatPtrBytes(get("base_indicator_rate")),
		DayConvention:     string(get("day_convention_cd")),
		AccruedInterest:   parseFloatPtrBytes(get("accrued_interest")),

		CurrentPeriodInterestRate:      parseFloatPtrBytes(get("current_period_interest_rate")),
		CurrentPeriodBaseIndicatorRate: parseFloatPtrBytes(get("current_period_base_indicator_rate")),
		RepricingRuleFirstEventFlg:     parseIntPtrBytes(get("repricing_rule_first_event_flg")),


		InterestPayStart:  parseTimePtrBytes(get("interest_payment_rule_start_dttm")),
		InterestPayPeriod: string(get("interest_payment_rule_period_cd")),
		InterestPayDayNum: parseIntPtrBytes(get("interest_payment_rule_day_num")),

		RegularPayStart:  parseTimePtrBytes(get("regular_payment_rule_start_dttm")),
		RegularPayPeriod: string(get("regular_payment_rule_period_cd")),
		RegularPayDayNum: parseIntPtrBytes(get("regular_payment_rule_day_num")),

		RepricingRuleStart:  parseTimePtrBytes(get("repricing_rule_start_dttm")),
		RepricingRulePeriod: string(get("repricing_rule_period_cd")),
		RepricingRuleDayNum: parseIntPtrBytes(get("repricing_rule_day_num")),
		RepricingDttmFloat:  string(get("repricing_dttm_schedule")),
		RepricingRateFloat:  string(get("repricing_dttm_rate_schedule")),
		RepricingRateFixed:  string(get("repricing_dttm_rate_schedule_fixed")),

		Product:         string(get("product")),
		BehaviorModelCd: string(get("behavior_model_cd")),

		ManualInterestPayment:  string(get("interest_payment")),
		ManualPrincipalPayment: string(get("principal_payment")),

		CapLimitInterestRate:   parseFloatPtrBytes(get("cap_limit_interest_rate")),
		FloorLimitInterestRate: parseFloatPtrBytes(get("floor_limit_interest_rate")),

		SubRateTypeCd:             string(get("sub_rate_type_cd")),
		SubInterestRate:           parseFloatPtrBytes(get("sub_interest_rate")),
		SubFloatIndicator:         string(get("sub_float_indicator")),
		SubPaymentRulePeriodCd:    string(get("sub_payment_rule_period_cd")),
		SubPaymentRuleDayNum:      parseIntPtrBytes(get("sub_payment_rule_day_num")),
		SubPaymentRuleStartDttm:   parseTimePtrBytes(get("sub_payment_rule_start_dttm")),
		SubRepricingRuleStartDttm: parseTimePtrBytes(get("sub_repricing_rule_start_dttm")),
		SubRepricingRulePeriodCd:  string(get("sub_repricing_rule_period_cd")),
		SubRepricingRuleDayNum:    parseIntPtrBytes(get("sub_repricing_rule_day_num")),
		SubCapLimitInterestRate:   parseFloatPtrBytes(get("sub_cap_limit_interest_rate")),
		SubFloorLimitInterestRate: parseFloatPtrBytes(get("sub_floor_limit_interest_rate")),
		SubCoeffIndex:             parseFloatPtrBytes(get("sub_coeff_index")),
		SubRepricingFirstEventFlg: parseIntPtrBytes(get("sub_repricing_rule_first_event_flg")),

		IndicatorLagCd:    string(get("indicator_lag_cd")),
		SubIndicatorLagCd: string(get("sub_indicator_lag_cd")),
	}
}

func parseDigits(b []byte) (int, bool) {
	n := 0
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

func parseTimeBytes(b []byte) time.Time {
	if len(b) < 10 {
		return time.Time{}
	}

	var year, month, day int
	var ok1, ok2, ok3 bool

	if b[4] == '-' || b[4] == '.' || b[4] == '/' {
		year, ok1 = parseDigits(b[0:4])
		month, ok2 = parseDigits(b[5:7])
		day, ok3 = parseDigits(b[8:10])
	} else {
		day, ok1 = parseDigits(b[0:2])
		month, ok2 = parseDigits(b[3:5])
		year, ok3 = parseDigits(b[6:10])
	}

	if !ok1 || !ok2 || !ok3 {
		return time.Time{}
	}
	return time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
}

func parseTimePtrBytes(b []byte) *time.Time {
	if len(b) < 10 {
		return nil
	}
	t := parseTimeBytes(b)
	if t.IsZero() {
		return nil
	}
	return &t
}

func parseFloatBytes(b []byte) float64 {
	if len(b) == 0 {
		return 0.0
	}
	if commaIdx := bytes.IndexByte(b, ','); commaIdx >= 0 {
		var stackBuf [32]byte
		var tmp []byte
		if len(b) <= len(stackBuf) {
			tmp = stackBuf[:len(b)]
		} else {
			tmp = make([]byte, len(b))
		}
		copy(tmp, b)
		for i := commaIdx; i < len(tmp); i++ {
			if tmp[i] == ',' {
				tmp[i] = '.'
			}
		}
		b = tmp
	}
	f, err := strconv.ParseFloat(string(b), 64)
	if err != nil {
		return 0.0
	}
	return f
}

func parseFloatPtrBytes(b []byte) *float64 {
	if len(b) == 0 {
		return nil
	}
	f := parseFloatBytes(b)
	return &f
}

func parseIntBytes(b []byte) int {
	if len(b) == 0 {
		return 0
	}
	i, err := strconv.Atoi(string(b))
	if err != nil {
		return 0
	}
	return i
}

func parseIntPtrBytes(b []byte) *int {
	if len(b) == 0 {
		return nil
	}
	i, err := strconv.Atoi(string(b))
	if err != nil {
		return nil
	}
	return &i
}

func parseCodeBytes(b []byte) string {
	res := make([]byte, len(b))
	for i := 0; i < len(b); i++ {
		c := b[i]
		if c >= 'a' && c <= 'z' {
			c -= 32
		}
		res[i] = c
	}
	return string(res)
}
