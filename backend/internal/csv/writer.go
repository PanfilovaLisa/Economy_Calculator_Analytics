package csv

import (
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"analytics/internal/cashflow"
)

var cashFlowHeaders = []string{
	"deal_id", "scenario", "currency", "discriminator", "behavior_model_cd", "rate_type",
	"report_dttm", "payment_type", "days_to_payment", "time_bucket",
	"start_dttm", "payment_dttm", "principal_amt", "interest_amt", "remaining_balance",
	"prev_rate", "current_rate",
	"sub_rate_type", "sub_interest_amt", "sub_prev_rate", "sub_current_rate",
}

type CSVWriter struct {
	f    *os.File // может быть nil при потоковой записи в http.ResponseWriter
	w    *csv.Writer
	path string
}

// NewStreamCSVWriter создаёт CSV-писатель поверх любого io.Writer (например, http.ResponseWriter)
func NewStreamCSVWriter(out io.Writer) (*CSVWriter, error) {
	w := csv.NewWriter(out)
	w.Comma = ';'

	if err := w.Write(cashFlowHeaders); err != nil {
		return nil, fmt.Errorf("write header: %w", err)
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, fmt.Errorf("flush header: %w", err)
	}

	return &CSVWriter{w: w}, nil
}

func NewCSVWriter(dir, sourceName string) (*CSVWriter, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("mkdir %s: %w", dir, err)
	}

	now := time.Now().Format("2006-01-02_15-04-05.000")
	base := strings.TrimSuffix(filepath.Base(sourceName), filepath.Ext(sourceName))
	base = sanitizeFileName(base)

	suffix := ""
	if base != "" {
		suffix = "_" + base
	}
	path := filepath.Join(dir, fmt.Sprintf("cashflows_%s%s.csv", now, suffix))

	f, err := os.Create(path)
	if err != nil {
		return nil, fmt.Errorf("create %s: %w", path, err)
	}

	w := csv.NewWriter(f)
	w.Comma = ';'

	if err := w.Write(cashFlowHeaders); err != nil {
		f.Close()
		return nil, fmt.Errorf("write header: %w", err)
	}

	return &CSVWriter{f: f, w: w, path: path}, nil
}

func (w *CSVWriter) Path() string { return w.path }

func (w *CSVWriter) WriteFlows(flows []cashflow.CashFlow) error {
	for _, cf := range flows {
		if err := w.w.Write(cashFlowRecord(cf)); err != nil {
			return fmt.Errorf("write row (deal %d): %w", cf.DealID, err)
		}
	}
	return nil
}

func (w *CSVWriter) Flush() error {
	w.w.Flush()
	return w.w.Error()
}

func (w *CSVWriter) Close() error {
	w.w.Flush()
	flushErr := w.w.Error()

	if w.f == nil {
		if flushErr != nil {
			return fmt.Errorf("flush: %w", flushErr)
		}
		return nil
	}

	syncErr := w.f.Sync()
	closeErr := w.f.Close()

	if flushErr != nil {
		return fmt.Errorf("flush: %w", flushErr)
	}
	if syncErr != nil {
		return fmt.Errorf("sync: %w", syncErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close: %w", closeErr)
	}
	return nil
}

func cashFlowRecord(cf cashflow.CashFlow) []string {
	return []string{
		strconv.Itoa(cf.DealID),
		cf.Scenario,
		cf.Currency,
		cf.Discriminator,
		cf.BehaviorModelCd,
		cf.RateType,
		cf.ReportDate.Format("02.01.2006"),
		cf.PaymentType,
		strconv.Itoa(cf.DaysToPayment),
		cf.TimeBucket,
		cf.StartDate.Format("02.01.2006"),
		cf.PaymentDate.Format("02.01.2006"),
		fmtMoney(cf.PrincipalAmount),
		fmtMoney(cf.InterestAmount),
		fmtMoney(cf.RemainingBalance),
		fmtRate(cf.PrevRate),
		fmtRate(cf.CurrentRate),
		cf.SubRateType,
		fmtMoney(cf.SubInterestAmount),
		fmtRate(cf.SubPrevRate),
		fmtRate(cf.SubCurrentRate),
	}
}

func SaveToCSV(flows []cashflow.CashFlow, outputDir string, sourceName string) error {
	w, err := NewCSVWriter(outputDir, sourceName)
	if err != nil {
		return err
	}
	if err := w.WriteFlows(flows); err != nil {
		_ = w.Close()
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	fmt.Printf("История сохранена в файл: %s\n", w.Path())
	return nil
}

func sanitizeFileName(s string) string {
	var b strings.Builder
	prevUnderscore := false
	for _, r := range s {
		isSafe := (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') ||
			r == '-' || r == '_'
		if isSafe {
			b.WriteRune(r)
			prevUnderscore = false
		} else if !prevUnderscore {
			b.WriteRune('_')
			prevUnderscore = true
		}
	}
	out := strings.Trim(b.String(), "_")
	if len(out) > 60 {
		out = out[:60]
	}
	return out
}

func fmtMoney(x float64) string {
	if x == 0 {
        x = 0
    }
	return strings.Replace(strconv.FormatFloat(x, 'f', 2, 64), ".", ",", 1)
}

func fmtRate(x float64) string {
	if x == 0 {
        x = 0
    }
	return strings.Replace(strconv.FormatFloat(x, 'f', -1, 64), ".", ",", 1)
}