// Command api menjalankan HTTP server proxy anime dengan graceful shutdown.
//
//	@title			Anime Be API
//	@version		1.0
//	@description	API proxy anime untuk frontend Next.js. Semua endpoint /api/v1/anime/* meneruskan ke Sanka Vollerei Anime API (/anime/*) dengan whitelist endpoint, cache, dan rate limit. Daftar endpoint: GET /api/v1/anime/sources.
//	@BasePath		/
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	_ "anime-be/docs" // registrasi spesifikasi Swagger
	"anime-be/internal/catalog"
	"anime-be/internal/config"
	"anime-be/internal/handler"
	"anime-be/internal/router"
	"anime-be/internal/service"
	"anime-be/internal/upstream"
	"anime-be/pkg/logger"
)

func main() {
	if err := run(); err != nil {
		slog.Error("application stopped with error", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	log := logger.New(cfg.App.Env, cfg.Log.Level)
	slog.SetDefault(log)
	gin.SetMode(ginMode(cfg.App.Env))

	upstreamClient := upstream.New(cfg.Upstream, log)
	animeSvc, closeCache := service.NewAnimeService(upstreamClient, cfg.Cache.MaxEntries, cfg.Cache.StaleFor)
	defer closeCache()
	animeH := handler.NewAnimeHandler(animeSvc, catalog.Routes(), router.AnimeBasePath)
	healthH := handler.NewHealthHandler(cfg.App.Name, upstreamClient.Status)
	log.Info("anime proxy ready", "upstream", cfg.Upstream.BaseURL,
		"rate_per_minute", cfg.Upstream.RatePerMinute, "endpoints", len(animeH.Routes()))

	r, err := router.New(router.Deps{Config: cfg, Logger: log, Health: healthH, Anime: animeH})
	if err != nil {
		return fmt.Errorf("build router: %w", err)
	}

	srv := &http.Server{
		Addr:              ":" + cfg.HTTP.Port,
		Handler:           r,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       cfg.HTTP.ReadTimeout,
		WriteTimeout:      cfg.HTTP.WriteTimeout,
		IdleTimeout:       60 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		log.Info("http server started", "addr", srv.Addr, "env", cfg.App.Env)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	// Tunggu Ctrl+C / SIGTERM (dikirim Docker dan Vercel saat stop).
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-serverErr:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
	}

	log.Info("shutting down server", "timeout", cfg.App.ShutdownTimeout.String())
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.App.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	log.Info("server stopped")
	return nil
}

func ginMode(env string) string {
	switch env {
	case config.EnvProduction:
		return gin.ReleaseMode
	case config.EnvTest:
		return gin.TestMode
	default:
		return gin.DebugMode
	}
}
