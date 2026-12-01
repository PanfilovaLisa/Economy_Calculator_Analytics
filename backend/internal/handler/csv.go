package handler

import (
	"errors"
	"net/http"
	"sync"

	"analytics/internal/cashflow"
	"analytics/internal/csv"
	"analytics/pkg/response"
	"analytics/internal/valuation"
)

func (h *CashFlowHandler) ExportCashFlowCSV() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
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

		h.log.Info("cashflow_csv: start", "file", fh.Filename, "size", fh.Size)

		// Создаём файл в папке "output" (папка создастся автоматически, если её нет)
		csvWriter, err := csv.NewCSVWriter("../output", fh.Filename)
		if err != nil {
			h.log.Error("init csv writer failed", "err", err)
			response.Json(w, map[string]string{"error": "internal error"}, http.StatusInternalServerError)
			return
		}

		var (
			mu        sync.Mutex
			writeErr  error
			rowsCount int
		)

		onFlows := func(deal cashflow.Deal, flowsByScenario map[string][]cashflow.CashFlow) error {
			flows := flowsByScenario["Baseline"]

			mu.Lock()
			defer mu.Unlock()

			if writeErr != nil {
				return writeErr
			}
			if err := csvWriter.WriteFlows(flows); err != nil {
				writeErr = err
				return err
			}
			rowsCount += len(flows)
			return nil
		}

		curves := cashflow.CurveSet{
			"Baseline": &valuation.ExcelTestCurve{},
		}
		stats, err := h.svc.ProcessPortfolio(r.Context(), file, curves, onFlows)
		if err != nil {
			_ = csvWriter.Close()
			h.log.Error("cashflow_csv: process failed", "err", err)
			response.Json(w, map[string]string{"error": "internal error"}, http.StatusInternalServerError)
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

		h.log.Info("cashflow_csv: done",
			"file", fh.Filename,
			"saved_to", csvWriter.Path(),
			"loaded", stats.Loaded,
			"rows", rowsCount,
			"deal_errors", len(stats.DealErrors),
		)

		response.Json(w, map[string]any{
			"status":           "success",
			"saved_to":         csvWriter.Path(),
			"deals":            stats.Loaded,
			"rows":             rowsCount,
			"deal_errors":      len(stats.DealErrors),
			"row_errors":       stats.RowErrors,
			"first_row_error":  stats.FirstRowError,
		}, http.StatusOK)
	}
}