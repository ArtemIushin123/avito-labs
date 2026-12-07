package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/ArtemIushin123/template/internal/config"
	"github.com/ArtemIushin123/template/internal/container"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var listen net.ListenConfig
	grpcListener, err := listen.Listen(ctx, "tcp", cfg.GRPCAddr)
	if err != nil {
		return fmt.Errorf("listen grpc: %w", err)
	}
	defer func() { _ = grpcListener.Close() }()

	cont, err := container.New(ctx, cfg)
	if err != nil {
		return fmt.Errorf("container: %w", err)
	}
	logger := cont.Logger

	chanErr := make(chan error, 2)
	go func() {
		if err := cont.Server.ListenAndServe(); err != nil {
			chanErr <- fmt.Errorf("serve http: %w", err)
		}
	}()
	go func() {
		if err := cont.GRPC.Serve(grpcListener); err != nil {
			chanErr <- fmt.Errorf("serve grpc: %w", err)
		}
	}()
	logger.InfoContext(ctx, "service started", "http_addr", cfg.HTTPAddr, "grpc_addr", grpcListener.Addr())

	select {
	case <-ctx.Done():
		stop()
		logger.Info("shutdown signal received")

		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()

		if err := cont.Shutdown(shutdownCtx); err != nil {
			logger.Error("forced shutdown", "error", err)
			return fmt.Errorf("shutdown: %w", err)
		}
		logger.Info("service stopped")
		return nil

	case err := <-chanErr:
		logger.Error("server stopped unexpectedly", "error", err)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()
		return errors.Join(fmt.Errorf("server stopped unexpectedly: %w", err), cont.Shutdown(shutdownCtx))
	}
}
