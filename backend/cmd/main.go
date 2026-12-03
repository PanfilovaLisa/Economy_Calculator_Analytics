package main

import (
	"log"
	"net/http"
	"time"

	"analytics/configs"
	"analytics/internal/cashflow"
	"analytics/internal/handler"
)

func main() {
	conf := configs.LoadConfig()

	router := http.NewServeMux()

	cashFlowService := cashflow.NewCashFlowService(conf)

	handler.NewCalcHandler(router, handler.CashFlowHandlerDeps{
		CashFlowService: cashFlowService,
		Config:          conf,
		CurveServiceURL: conf.Curve.ServiceURL,
	})

	server := &http.Server{
		Addr:              conf.Server.Addr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       5 * time.Minute,
		WriteTimeout:      10 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}

	log.Printf("Сервер запущен на %s (workers=%d, curve_url=%q)",
		conf.Server.Addr, conf.Server.Workers, conf.Curve.ServiceURL)

	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("ОШИБКА ЗАПУСКА СЕРВЕРА: %v", err)
	}
}
