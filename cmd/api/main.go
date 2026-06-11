package main

import (
	"context"
	"log"
	"os"

	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/app"
	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/db"
	"github.com/ChanreachTry/mending-backend/internal/logger"
)

func main() {
	if err := run(); err != nil {
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		log.Printf("failed to load config: %v", err)
		return err
	}

	zaplogger, err := logger.New(&cfg.Server)
	if err != nil {
		log.Printf("failed to initialize logger: %v", err)
		return err
	}
	defer func() {
		_ = zaplogger.Sync()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), cfg.Database.StartupTimeout)
	defer cancel()

	database, err := db.New(ctx, &cfg.Database)
	if err != nil {
		zaplogger.Error("failed to connect to database", zap.Error(err))
		return err
	}
	defer database.Close()

	server, err := app.NewServer(cfg, database, zaplogger)
	if err != nil {
		zaplogger.Error("failed to create server", zap.Error(err))
		return err
	}
	if err := server.Run(); err != nil {
		zaplogger.Error("server exited with error", zap.Error(err))
		return err
	}

	return nil
}
