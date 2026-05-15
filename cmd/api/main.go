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

	logger, err := logger.New(&cfg.Server)
	if err != nil {
		log.Printf("failed to initialize logger: %v", err)
		return err
	}
	defer func() {
		_ = logger.Sync()
	}()

	database, err := db.New(context.Background(), &cfg.Database)
	if err != nil {
		logger.Error("failed to connect to database", zap.Error(err))
		return err
	}
	defer database.Close()

	server := app.NewServer(cfg, database, logger)
	if err := server.Run(); err != nil {
		logger.Error("server exited with error", zap.Error(err))
		return err
	}

	return nil
}
