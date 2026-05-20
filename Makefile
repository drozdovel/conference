.PHONY: run build tidy migrate docker-up docker-down docker-logs web-dev web-build e2e-api

run: ## Run the API server (loads .env)
	go run ./cmd/server

build: ## Build the API server binary
	go build -o bin/server ./cmd/server

tidy: ## Resolve Go module dependencies
	go mod tidy

migrate: ## Apply DB migrations and exit
	go run ./cmd/server -migrate

docker-up: ## Start infra: postgres + redis + livekit + egress
	docker compose up -d

docker-down: ## Stop infra
	docker compose down

docker-logs: ## Tail infra logs
	docker compose logs -f

web-dev: ## Run the frontend dev server
	cd web && npm run dev

web-build: ## Build the frontend for production
	cd web && npm run build

e2e-api: ## Start local infra + API and run the basic HTTP API e2e flow
	./scripts/e2e-api.sh
