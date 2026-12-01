package handler

import (
	"log/slog"
	"net/http"
	"sync"
	"time"

	"analytics/configs"
	"analytics/internal/cashflow"
	"analytics/internal/valuation"
	"analytics/pkg/response"
)

type CashFlowHandlerDeps struct {
	CashFlowService *cashflow.CashFlowService
	Config          *configs.Config
	Logger          *slog.Logger
}

type CashFlowHandler struct {
	svc       *cashflow.CashFlowService
	conf      *configs.Config
	log       *slog.Logger
	maxUpload int64
}

func NewCashFlowHandler(router *http.ServeMux, deps CashFlowHandlerDeps) {
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}

	h := &CashFlowHandler{
		svc:       deps.CashFlowService,
		conf:      deps.Config,
		log:       logger,
		maxUpload: 1 << 30, // 32 MB
	}
	// if deps.Config != nil && deps.Config.Server.MaxUploadBytes > 0 {
	// 	h.maxUpload = deps.Config.Server.MaxUploadBytes
	// }

	router.HandleFunc("POST /calculate", h.Calculate())
}

type calcResponse struct {
	Status             string                   `json:"status"`
	DealsLoaded        int                      `json:"deals_loaded"`
	CashflowsGenerated int                      `json:"cashflows_generated"`
	Errors             int                      `json:"errors"`
	RowErrors          int                      `json:"row_errors"`
	FirstDealError     string                   `json:"first_deal_error,omitempty"`
	FirstRowError      string                   `json:"first_row_error,omitempty"`
	TotalPV            float64                  `json:"total_pv"`
	Timings            map[string]time.Duration `json:"timings,omitempty"`
}

func (h *CashFlowHandler) Calculate() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handlerStart := time.Now()

		// 1. Получаем файл напрямую (без ParseMultipartForm и MaxBytesReader)
		file, fh, err := r.FormFile("file")
		if err != nil {
			response.Json(w, map[string]string{"error": "file required (field 'file')"}, http.StatusBadRequest)
			return
		}
		defer file.Close()

		// 2. Проверяем размер вручную
		if fh.Size > h.maxUpload {
			response.Json(w, map[string]string{"error": "file too large"}, http.StatusRequestEntityTooLarge)
			return
		}

		h.log.Info("calculate: start", "file", fh.Filename, "size", fh.Size)

		var (
			mu         sync.Mutex
			flowsCount int
			// allFlows   []cashflow.CashFlow
			totalPV    float64
			valTimings time.Duration
		)

		testCurve := &valuation.FlatCurve{AnnualRate: 0.15}

		// 3. Колбэк для обработки каждой сделки
		onFlows := func(deal cashflow.Deal, flows []cashflow.CashFlow) error {
			valStart := time.Now()

			// Создаем ЛОКАЛЬНЫЙ движок для этой сделки
			localEngine := valuation.NewEngine()

			// Вызов через дженерик. Никакой конвертации!
			dealPV, err := valuation.CalculatePV(localEngine, flows, testCurve)
			if err != nil {
				return &cashflow.DealError{DealID: deal.DealID, Err: err}
			}

			mu.Lock()
			totalPV += dealPV
			valTimings += time.Since(valStart)
			// allFlows = append(allFlows, flows...) // Оставляем для подсчета CashflowsGenerated
			flowsCount += len(flows)
			mu.Unlock()

			return nil
		}

		stats, err := h.svc.ProcessPortfolio(r.Context(), file, onFlows)
		if err != nil {
			h.log.Error("process failed", "err", err)
			response.Json(w, map[string]string{"error": "internal error"}, http.StatusInternalServerError)
			return
		}

		h.log.Info("calculate: done",
			"file", fh.Filename,
			"loaded", stats.Loaded,
			"generated", flowsCount,
			// "generated", len(allFlows),
			"errors", len(stats.DealErrors),
			"total_pv", totalPV,
		)

		firstDeal := ""
		if len(stats.DealErrors) > 0 {
			firstDeal = stats.DealErrors[0].Error()
		}

		resp := calcResponse{
			Status:             "success",
			DealsLoaded:        stats.Loaded,
			CashflowsGenerated: flowsCount,
			// CashflowsGenerated: len(allFlows),
			Errors:             len(stats.DealErrors),
			RowErrors:          stats.RowErrors,
			FirstDealError:     firstDeal,
			FirstRowError:      stats.FirstRowError,
			TotalPV:            totalPV,
		}

		resp.Timings = map[string]time.Duration{
			"csv_parsing":   stats.TimeParseCSV / 1_000_000_000,
			"generate_cf":   stats.TimeGenerateCF / 1_000_000_000,
			"valuation":     valTimings / 1_000_000_000,
			"total_service": stats.TimeProcessPortfolio / 1_000_000_000,
			"total_handler": time.Since(handlerStart) / 1_000_000_000,
		}

		response.Json(w, resp, http.StatusOK)
	}
}
