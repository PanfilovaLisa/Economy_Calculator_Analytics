package main

import (
	"log"
	"net/http"
	"net/http/pprof"
	"time"

	"analytics/configs"
	"analytics/internal/cashflow"
	"analytics/internal/handler"
)

func main() {
	conf := configs.LoadConfig()

	router := http.NewServeMux()

	// Подключение pprof к роутеру
	router.HandleFunc("/debug/pprof/", pprof.Index)
	router.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	router.HandleFunc("/debug/pprof/profile", pprof.Profile)
	router.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	router.HandleFunc("/debug/pprof/trace", pprof.Trace)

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
		ReadTimeout:       900 * time.Second,
		WriteTimeout:      1600 * time.Second,
		IdleTimeout:       1600 * time.Second,
	}

	log.Printf("Сервер запущен на %s (workers=%d, curve_url=%q)",
		conf.Server.Addr, conf.Server.Workers, conf.Curve.ServiceURL)

	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("ОШИБКА ЗАПУСКА СЕРВЕРА: %v", err)
	}
}
