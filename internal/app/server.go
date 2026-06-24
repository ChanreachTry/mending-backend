package app

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/db"
)

type Server struct {
	server         *http.Server
	cfg            *config.Config
	logger         *zap.Logger
	shutdownCancel context.CancelFunc
}

func NewServer(cfg *config.Config, database *db.DB, logger *zap.Logger) (*Server, error) {
	shutdownCtx, shutdownCancel := context.WithCancel(context.Background())

	router, err := NewRouter(cfg, database, logger, shutdownCtx)
	if err != nil {
		shutdownCancel()
		return nil, fmt.Errorf("create router: %w", err)
	}

	return &Server{
		server: &http.Server{
			Addr:         fmt.Sprintf(":%s", cfg.Server.Port),
			Handler:      router.Engine(),
			ReadTimeout:  cfg.Server.ReadTimeout,
			WriteTimeout: cfg.Server.WriteTimeout,
			IdleTimeout:  cfg.Server.IdleTimeout,
		},
		cfg:            cfg,
		logger:         logger,
		shutdownCancel: shutdownCancel,
	}, nil
}

func (s *Server) Run() error {
	errCh := make(chan error, 1)
	go s.startHTTPServer(errCh)

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-errCh:
		return err
	case sig := <-quit:
		s.logger.Info("shutdown signal received", zap.String("signal", sig.String()))
	}

	return s.shutdown()
}

func (s *Server) startHTTPServer(errCh chan<- error) {
	s.logger.Info("server starting", zap.String("addr", s.server.Addr))

	if err := s.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		errCh <- fmt.Errorf("listen and serve: %w", err)
		return
	}

	close(errCh)
}

func (s *Server) shutdown() error {
	s.shutdownCancel()

	ctx, cancel := context.WithTimeout(context.Background(), s.cfg.Server.ShutdownTimeout)
	defer cancel()

	s.logger.Info("server shutting down", zap.Duration("timeout", s.cfg.Server.ShutdownTimeout))

	if err := s.server.Shutdown(ctx); err != nil {
		_ = s.server.Close()
		if err == context.DeadlineExceeded {
			s.logger.Warn("server shutdown deadline exceeded; forced close completed")
			return nil
		}
		return fmt.Errorf("server shutdown: %w", err)
	}

	s.logger.Info("server stopped")
	return nil
}
