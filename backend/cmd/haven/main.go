package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Flint-lab-art/Haven/backend/internal/app"
	"github.com/Flint-lab-art/Haven/backend/internal/config"
	"github.com/Flint-lab-art/Haven/backend/internal/store"
)

func main() {
	cfg := config.Load()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	database, err := store.Open(ctx, config.DatabasePath(cfg.DBPath))
	if err != nil {
		log.Fatal(err)
	}
	defer database.Close()

	serverApp := app.New(cfg, database)
	serverApp.Start(ctx)
	server := &http.Server{
		Addr:              cfg.BindHost + ":" + cfg.BindPort,
		Handler:           serverApp.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("shutdown HTTP server: %v", err)
		}
	}()
	log.Printf("Haven listening on %s", server.Addr)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
