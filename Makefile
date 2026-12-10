.PHONY: run build test migrate worker docker-up docker-down docker-logs

run:
	go run ./cmd/server

build:
	go build -o bin/teachers-calls ./cmd/server

test:
	go test ./...

migrate:
	go run ./cmd/server -migrate

worker:
	go run ./cmd/server -worker

docker-up:
	docker compose up -d --wait

docker-down:
	docker compose down

docker-logs:
	docker compose logs -f
