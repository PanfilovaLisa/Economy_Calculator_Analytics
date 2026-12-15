package handler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"analytics/configs"
	"analytics/internal/cashflow"
	"analytics/internal/csv"
	"analytics/internal/curve"
	"analytics/internal/valuation"
	"analytics/pkg/response"
)

const (
	baselineScenario       = "Baseline"
	maxCashflowDeals       = 100
	maxDetailedDeals       = 10000
	maxDetailedBucketDeals = 2000
)

var stressScenarios = []string{
	"Parallel_Up",
	"Parallel_Down",
	"Short_Up",
	"Short_Down",
	"Steepener",
	"Flattener",
}

type CashFlowHandlerDeps struct {
	CashFlowService *cashflow.CashFlowService
	ValuationEngine valuation.DealValuer
	Config          *configs.Config
	Logger          *slog.Logger
	CurveServiceURL string
}

type CashFlowHandler struct {
	svc             *cashflow.CashFlowService
	valProv         valuation.DealValuer
	conf            *configs.Config
	log             *slog.Logger
	maxUpload       int64
	curveServiceURL string
	outputDir       string
}

func NewCalcHandler(router *http.ServeMux, deps CashFlowHandlerDeps) {
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}

	valProv := deps.ValuationEngine
	if valProv == nil {
		valProv = valuation.NewProvider()
	}

	curveURL := deps.CurveServiceURL
	if curveURL == "" && deps.Config != nil {
		curveURL = deps.Config.Curve.ServiceURL
	}

	outputDir := "../output"
	if deps.Config != nil && deps.Config.Output.Dir != "" {
		outputDir = deps.Config.Output.Dir
	}

	h := &CashFlowHandler{
		svc:             deps.CashFlowService,
		valProv:         valProv,
		conf:            deps.Config,
		log:             logger,
		maxUpload:       1 << 30,
		curveServiceURL: curveURL,
		outputDir:       outputDir,
	}
	if deps.Config != nil && deps.Config.Server.MaxUploadBytes > 0 {
		h.maxUpload = deps.Config.Server.MaxUploadBytes
	}

	router.HandleFunc("GET /health", h.Health())
	router.HandleFunc("GET /scenarios", h.Scenarios())
	router.HandleFunc("POST /calculate", h.Calculate())
	router.HandleFunc("POST /cashflow/csv", h.ExportCashFlowCSV())
}

type calcResponse struct {
	CurveDate       string  `json:"curve_date"`
	ScenarioVersion *string `json:"scenario_version"`

	Results []dealResultDTO `json:"results,omitempty"`
	Errors  []dealErrorDTO  `json:"errors,omitempty"`

	SummaryOnly       bool                          `json:"summary_only,omitempty"`
	DealsLoaded       int                           `json:"deals_loaded"`
	DealsErrors       int                           `json:"deals_errors"`
	TotalNPV          map[string]float64            `json:"total_npv,omitempty"`
	TotalDNPV         map[string]float64            `json:"total_dnpv,omitempty"`
	TotalEC           float64                       `json:"total_ec,omitempty"`
	TotalNPVByBucket  map[string]map[string]float64 `json:"total_npv_by_bucket,omitempty"`
	TotalDNPVByBucket map[string]map[string]float64 `json:"total_dnpv_by_bucket,omitempty"`
}

type dealResultDTO struct {
	DealID       int                           `json:"deal_id"`
	NPV          map[string]float64            `json:"npv"`
	NPVByBucket  map[string]map[string]float64 `json:"npv_by_bucket,omitempty"`
	DNPV         map[string]float64            `json:"dnpv"`
	DNPVByBucket map[string]map[string]float64 `json:"dnpv_by_bucket,omitempty"`
	EC           float64                       `json:"ec"`
	Cashflow     []cashflow.CashFlow           `json:"cashflow,omitempty"`
}

type dealErrorDTO struct {
	DealID int    `json:"deal_id"`
	Error  string `json:"error"`
}

func (h *CashFlowHandler) Health() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		response.Json(w, map[string]string{"status": "ok"}, http.StatusOK)
	}
}

func (h *CashFlowHandler) Scenarios() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		response.Json(w, map[string]any{
			"baseline":  baselineScenario,
			"scenarios": stressScenarios,
		}, http.StatusOK)
	}
}

var (
	errTooManyCashflowDeals = errors.New("too many deals for include_cashflow=true")
	errTooManyDetailedDeals = errors.New("too many deals for detailed per-deal response")
)

func (h *CashFlowHandler) loadCurves(ctx context.Context, reportDate time.Time) (cashflow.CurveBatch, error) {
	if h.curveServiceURL == "" {
		return cashflow.CurveBatch{Curves: fallbackTestCurves()}, nil
	}

	dateStr := reportDate.Format("2006-01-02")
	fetched, err := curve.FetchAllCurves(ctx, h.curveServiceURL, dateStr)
	if err != nil {
		return cashflow.CurveBatch{}, err
	}

	curves := make(cashflow.CurveSet, len(fetched.Curves))
	for scenName, cl := range fetched.Curves {
		curves[scenName] = cl
	}
	return cashflow.CurveBatch{
		Curves:          curves,
		ScenarioVersion: fetched.ScenarioVersion,
	}, nil
}

func (h *CashFlowHandler) Calculate() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handlerStart := time.Now()

		ct := r.Header.Get("Content-Type")
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(ct)), "multipart/form-data") {
			response.Json(w, map[string]string{"error": "unsupported Content-Type: expected multipart/form-data"}, http.StatusUnsupportedMediaType)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, h.maxUpload)
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				response.Json(w, map[string]string{"error": "file too large"}, http.StatusRequestEntityTooLarge)
				return
			}
			response.Json(w, map[string]string{"error": "bad form: " + err.Error()}, http.StatusBadRequest)
			return
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}

		file, fh, err := r.FormFile("file")
		if err != nil {
			response.Json(w, map[string]string{"error": "file required (field 'file')"}, http.StatusBadRequest)
			return
		}
		defer file.Close()

		if fh.Size > h.maxUpload {
			response.Json(w, map[string]string{"error": "file too large"}, http.StatusRequestEntityTooLarge)
			return
		}

		includeCashflow := strings.EqualFold(r.FormValue("include_cashflow"), "true")
		includeBuckets := strings.EqualFold(r.FormValue("include_buckets"), "true")
		summaryOnly := strings.EqualFold(r.FormValue("summary_only"), "true")

		format := strings.ToLower(strings.TrimSpace(r.FormValue("format")))
		if format == "" {
			format = "json"
		}
		if format != "json" && format != "csv" {
			response.Json(w, map[string]string{"error": "unsupported format: expected json or csv"}, http.StatusBadRequest)
			return
		}

		if format == "csv" {
			// CSV-выгрузка всегда требует cashflow и несовместима с summary_only.
			includeCashflow = true
			summaryOnly = false
		}

		if summaryOnly && includeCashflow {
			response.Json(w, map[string]string{"error": "include_cashflow cannot be used with summary_only=true"}, http.StatusBadRequest)
			return
		}

		h.log.Info("calculate: start",
			"file", fh.Filename,
			"size", fh.Size,
			"include_cashflow", includeCashflow,
			"include_buckets", includeBuckets,
			"summary_only", summaryOnly,
			"format", format,
		)

		var (
			mu              sync.Mutex
			dealsLoaded     atomic.Int64
			scenarioVersion *string
		)

		var totalNPV map[string]float64
		var totalDNPV map[string]float64
		var totalNPVByBucket map[string]map[string]float64
		var totalDNPVByBucket map[string]map[string]float64
		if summaryOnly {
			totalNPV = make(map[string]float64)
			totalDNPV = make(map[string]float64)
			if includeBuckets {
				totalNPVByBucket = make(map[string]map[string]float64)
				totalDNPVByBucket = make(map[string]map[string]float64)
			}
		}

		results := make([]dealResultDTO, 0)

		onFlows := func(deal cashflow.Deal, batch cashflow.CurveBatch, flowsByScenario map[string][]cashflow.CashFlow) error {
			cnt := dealsLoaded.Add(1)

			if includeCashflow && cnt > maxCashflowDeals {
				dealsLoaded.Add(-1)
				return fmt.Errorf("%w: include_cashflow=true supports at most %d deals (use POST /cashflow/csv for large portfolios)",
					errTooManyCashflowDeals, maxCashflowDeals)
			}

			if !summaryOnly {
				if includeBuckets && cnt > maxDetailedBucketDeals {
					dealsLoaded.Add(-1)
					return fmt.Errorf("%w: include_buckets=true without summary_only=true supports at most %d deals (pass summary_only=true)",
						errTooManyDetailedDeals, maxDetailedBucketDeals)
				}
				if !includeBuckets && cnt > maxDetailedDeals {
					dealsLoaded.Add(-1)
					return fmt.Errorf("%w: detailed response supports at most %d deals (pass summary_only=true)",
						errTooManyDetailedDeals, maxDetailedDeals)
				}
			}

			valRes, err := h.valProv.EvaluateDeal(deal, flowsByScenario, batch.Curves, includeBuckets)
			if err != nil {
				return &cashflow.DealError{DealID: deal.DealID, Err: err}
			}

			mu.Lock()
			defer mu.Unlock()

			if scenarioVersion == nil && batch.ScenarioVersion != nil {
				scenarioVersion = batch.ScenarioVersion
			}

			if summaryOnly {
				for scen, npv := range valRes.NPV {
					totalNPV[scen] += npv
				}
				for scen, dnpv := range valRes.DNPV {
					totalDNPV[scen] += dnpv
				}
				if includeBuckets {
					for scen, buckets := range valRes.NPVByBucket {
						if totalNPVByBucket[scen] == nil {
							totalNPVByBucket[scen] = make(map[string]float64)
						}
						for b, v := range buckets {
							totalNPVByBucket[scen][b] += v
						}
					}
					for scen, buckets := range valRes.DNPVByBucket {
						if totalDNPVByBucket[scen] == nil {
							totalDNPVByBucket[scen] = make(map[string]float64)
						}
						for b, v := range buckets {
							totalDNPVByBucket[scen][b] += v
						}
					}
				}
			} else {
				dto := dealResultDTO{
					DealID:       deal.DealID,
					NPV:          valRes.NPV,
					NPVByBucket:  valRes.NPVByBucket,
					DNPV:         valRes.DNPV,
					DNPVByBucket: valRes.DNPVByBucket,
					EC:           valRes.EC,
				}
				if includeCashflow {
					dto.Cashflow = flattenScenarioFlows(flowsByScenario)
				}
				results = append(results, dto)
			}
			return nil
		}

		stats, err := h.svc.ProcessPortfolio(r.Context(), file, h.loadCurves, onFlows, !includeCashflow)
		if err != nil {
			var curveErr *curve.CurveNotAvailableError
			if errors.As(err, &curveErr) {
				response.Json(w, map[string]string{"error": curveErr.Error()}, http.StatusServiceUnavailable)
				return
			}
			if errors.Is(err, errTooManyCashflowDeals) || errors.Is(err, errTooManyDetailedDeals) {
				response.Json(w, map[string]string{"error": err.Error()}, http.StatusRequestEntityTooLarge)
				return
			}
			response.Json(w, map[string]string{"error": err.Error()}, http.StatusBadRequest)
			return
		}

		curveDateStr := ""
		if !stats.ReportDate.IsZero() {
			curveDateStr = stats.ReportDate.Format("2006-01-02")
		}

		totalLoaded := stats.Loaded
		totalErrs := len(stats.DealErrors)

		h.log.Info("calculate: done",
			"file", fh.Filename,
			"curve_date", curveDateStr,
			"loaded", totalLoaded,
			"errors", totalErrs,
			"summary_only", summaryOnly,
			"format", format,
			"total_time", time.Since(handlerStart).Round(time.Millisecond).String(),
		)

		if format == "csv" {
			sort.Slice(results, func(i, j int) bool { return results[i].DealID < results[j].DealID })
			var sb strings.Builder
			sb.WriteString(cashflow.CashFlowCSVHeader())
			for _, res := range results {
				for _, cf := range res.Cashflow {
					sb.WriteString(cf.ToCSVRow())
				}
			}
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Header().Set("Content-Disposition", `attachment; filename="cashflow.csv"`)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(sb.String()))
			return
		}

		if summaryOnly {
			for k, v := range totalNPV {
				totalNPV[k] = valuation.Round2(v)
			}
			for k, v := range totalDNPV {
				totalDNPV[k] = valuation.Round2(v)
			}
			for scen, buckets := range totalNPVByBucket {
				for b, v := range buckets {
					totalNPVByBucket[scen][b] = valuation.Round2(v)
				}
			}
			for scen, buckets := range totalDNPVByBucket {
				for b, v := range buckets {
					totalDNPVByBucket[scen][b] = valuation.Round2(v)
				}
			}

			ecMin := math.MaxFloat64
			for _, dnpv := range totalDNPV {
				if dnpv < ecMin {
					ecMin = dnpv
				}
			}
			if ecMin == math.MaxFloat64 {
				ecMin = 0
			}
			totalEC := valuation.Round2(ecMin)

			response.Json(w, calcResponse{
				CurveDate:         curveDateStr,
				ScenarioVersion:   scenarioVersion,
				SummaryOnly:       true,
				DealsLoaded:       totalLoaded,
				DealsErrors:       totalErrs,
				TotalNPV:          totalNPV,
				TotalDNPV:         totalDNPV,
				TotalEC:           totalEC,
				TotalNPVByBucket:  totalNPVByBucket,
				TotalDNPVByBucket: totalDNPVByBucket,
			}, http.StatusOK)
			return
		}

		sort.Slice(results, func(i, j int) bool { return results[i].DealID < results[j].DealID })
		errDTOs := make([]dealErrorDTO, 0, len(stats.DealErrors))
		for _, de := range stats.DealErrors {
			errDTOs = append(errDTOs, dealErrorDTO{DealID: de.DealID, Error: de.Err.Error()})
		}
		sort.Slice(errDTOs, func(i, j int) bool { return errDTOs[i].DealID < errDTOs[j].DealID })

		response.Json(w, calcResponse{
			CurveDate:       curveDateStr,
			ScenarioVersion: scenarioVersion,
			DealsLoaded:     totalLoaded,
			DealsErrors:     totalErrs,
			Results:         results,
			Errors:          errDTOs,
		}, http.StatusOK)
	}
}

func flattenScenarioFlows(flowsByScenario map[string][]cashflow.CashFlow) []cashflow.CashFlow {
	total := 0
	for _, list := range flowsByScenario {
		total += len(list)
	}
	out := make([]cashflow.CashFlow, 0, total)

	if base, ok := flowsByScenario[baselineScenario]; ok {
		out = append(out, base...)
	}
	for _, scen := range stressScenarios {
		if flows, ok := flowsByScenario[scen]; ok {
			out = append(out, flows...)
		}
	}
	return out
}

func (h *CashFlowHandler) ExportCashFlowCSV() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handlerStart := time.Now()

		ct := r.Header.Get("Content-Type")
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(ct)), "multipart/form-data") {
			response.Json(w, map[string]string{"error": "unsupported Content-Type: expected multipart/form-data"}, http.StatusUnsupportedMediaType)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, h.maxUpload)
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				response.Json(w, map[string]string{"error": "file too large"}, http.StatusRequestEntityTooLarge)
				return
			}
			response.Json(w, map[string]string{"error": "bad form: " + err.Error()}, http.StatusBadRequest)
			return
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}

		file, fh, err := r.FormFile("file")
		if err != nil {
			response.Json(w, map[string]string{"error": "file required (field 'file')"}, http.StatusBadRequest)
			return
		}
		defer file.Close()

		if fh.Size > h.maxUpload {
			response.Json(w, map[string]string{"error": "file too large"}, http.StatusRequestEntityTooLarge)
			return
		}

		h.log.Info("cashflow_csv: start", "file", fh.Filename, "size", fh.Size)

		csvWriter, err := csv.NewCSVWriter(h.outputDir, fh.Filename)
		if err != nil {
			h.log.Error("init csv writer failed", "err", err)
			response.Json(w, map[string]string{"error": "internal error"}, http.StatusInternalServerError)
			return
		}

		var (
			mu        sync.Mutex
			writeErr  error
			rowsCount atomic.Int64
		)

		onFlows := func(deal cashflow.Deal, batch cashflow.CurveBatch, flowsByScenario map[string][]cashflow.CashFlow) error {
			orderedFlows := flattenScenarioFlows(flowsByScenario)

			mu.Lock()
			defer mu.Unlock()

			if writeErr != nil {
				return writeErr
			}

			if err := csvWriter.WriteFlows(orderedFlows); err != nil {
				writeErr = err
				return err
			}
			rowsCount.Add(int64(len(orderedFlows)))
			return nil
		}

		stats, err := h.svc.ProcessPortfolio(r.Context(), file, h.loadCurves, onFlows, false)
		if err != nil {
			_ = csvWriter.Close()
			var curveErr *curve.CurveNotAvailableError
			if errors.As(err, &curveErr) {
				response.Json(w, map[string]string{"error": curveErr.Error()}, http.StatusServiceUnavailable)
				return
			}
			h.log.Error("cashflow_csv: process failed", "err", err)
			response.Json(w, map[string]string{"error": err.Error()}, http.StatusBadRequest)
			return
		}
		if writeErr != nil {
			_ = csvWriter.Close()
			h.log.Error("cashflow_csv: write failed", "err", writeErr)
			response.Json(w, map[string]string{"error": "failed to write csv"}, http.StatusInternalServerError)
			return
		}

		if err := csvWriter.Close(); err != nil {
			h.log.Error("cashflow_csv: close writer failed", "err", err)
			response.Json(w, map[string]string{"error": "internal error"}, http.StatusInternalServerError)
			return
		}

		totalRows := int(rowsCount.Load())

		h.log.Info("cashflow_csv: done",
			"file", fh.Filename,
			"saved_to", csvWriter.Path(),
			"loaded", stats.Loaded,
			"rows", totalRows,
			"deal_errors", len(stats.DealErrors),
			"total_time", time.Since(handlerStart).Round(time.Millisecond).String(),
		)

		response.Json(w, map[string]any{
			"status":          "success",
			"saved_to":        csvWriter.Path(),
			"deals":           stats.Loaded,
			"rows":            totalRows,
			"deal_errors":     len(stats.DealErrors),
			"row_errors":      stats.RowErrors,
			"first_row_error": stats.FirstRowError,
		}, http.StatusOK)
	}
}