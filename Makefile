-include .env

APP_ENV ?= development
DATABASE_URL ?= postgres://username:password@localhost:5432/mending?sslmode=disable
MIGRATIONS_DIR ?= ./migrations

.PHONY: help
help: ## Show this help message
	@echo "Usage: make [target]"
	@echo ""
	@echo "Targets:"
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' Makefile | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2}'

.PHONY: run
run: ## Run the application
	go run cmd/api/main.go

.PHONY: migrate-up
migrate-up: ## Apply all up migrations
	goose -dir $(MIGRATIONS_DIR) postgres "$(DATABASE_URL)" up

.PHNOY: migrate-up-to
migrate-up-to: ## Apply up migrations up to a specific version (usage: make migrate-up-to version=your_migration_version)
ifndef version
	$(error Migration version is required. Usage: make migrate-up-to version=your_migration_version)
endif
	goose -dir $(MIGRATIONS_DIR) postgres "$(DATABASE_URL)" up-to $(version)

.PHONY: migrate-down
migrate-down: ## Apply all down migrations
	goose -dir $(MIGRATIONS_DIR) postgres "$(DATABASE_URL)" down

.PHONY: migrate-down-to
migrate-down-to: ## Apply down migrations down to a specific version (usage: make migrate-down-to version=your_migration_version)
ifndef version
	$(error Migration version is required. Usage: make migrate-down-to version=your_migration_version)
endif
	goose -dir $(MIGRATIONS_DIR) postgres "$(DATABASE_URL)" down-to $(version)

.PHONY: migrate-status
migrate-status: ## Show the status of all migrations
	goose -dir $(MIGRATIONS_DIR) postgres "$(DATABASE_URL)" status

.PHONY: migrate-rollback
migrate-rollback: ## Rollback the last applied migration
	goose -dir $(MIGRATIONS_DIR) postgres "$(DATABASE_URL)" down

.PHONY: migrate-reset
migrate-reset: ## Reset the database by applying all down migrations and then all up migrations
ifeq ($(APP_ENV), production)
	$(error "Cannot reset database in production environment")
endif
	goose -dir $(MIGRATIONS_DIR) postgres "$(DATABASE_URL)" reset

.PHONY: migrate-create
migrate-create: ## Create a new migration file (usage: make migrate-create name=your_migration_name)
ifndef name
	$(error "Migration name is required. Usage: make migrate-create name=your_migration_name")
endif
	goose -dir $(MIGRATIONS_DIR) create $(name) sql
