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
		log:       logger,
		maxUpload: 1 << 30, // 1 GB
	}

	router.HandleFunc("POST /calculate", h.Calculate())
}

type calcResponse struct {
	Status             string  `json:"status"`
	DealsLoaded        int     `json:"deals_loaded"`
	CashflowsGenerated int     `json:"cashflows_generated"`
	Errors             int     `json:"errors"`
	RowErrors          int     `json:"row_errors"`
	FirstDealError     string  `json:"first_deal_error,omitempty"`
	FirstRowError      string  `json:"first_row_error,omitempty"`
	TotalPV            float64 `json:"total_pv"`
	DurationMs         int64   `json:"duration_ms"`
}

func (h *CashFlowHandler) Calculate() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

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

		h.log.Info("calculate: start", "file", fh.Filename, "size", fh.Size)

		var (
			mu         sync.Mutex
			flowsCount int
			totalPV    float64
		)

		testCurve := &valuation.FlatCurve{AnnualRate: 0.15}

		onFlows := func(deal cashflow.Deal, flows []cashflow.CashFlow) error {
			localEngine := valuation.NewEngine()

			dealPV, err := valuation.CalculatePV(localEngine, flows, testCurve)
			if err != nil {
				return &cashflow.DealError{DealID: deal.DealID, Err: err}
			}

			mu.Lock()
			totalPV += dealPV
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

		firstDeal := ""
		if len(stats.DealErrors) > 0 {
			firstDeal = stats.DealErrors[0].Error()
		}

		durationMs := time.Since(start).Milliseconds()

		h.log.Info("calculate: done",
			"file", fh.Filename,
			"loaded", stats.Loaded,
			"generated", flowsCount,
			"errors", len(stats.DealErrors),
			"duration_ms", durationMs,
		)

		response.Json(w, calcResponse{
			Status:             "success",
			DealsLoaded:        stats.Loaded,
			CashflowsGenerated: flowsCount,
			Errors:             len(stats.DealErrors),
			RowErrors:          stats.RowErrors,
			FirstDealError:     firstDeal,
			FirstRowError:      stats.FirstRowError,
			TotalPV:            totalPV,
			DurationMs:         durationMs,
		}, http.StatusOK)
	}
}
