.DEFAULT_GOAL := help
.PHONY: help tidy vet test build run login doctor

help:
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-10s\033[0m %s\n", $$1, $$2}'

tidy: ## go mod tidy
	go mod tidy

vet: ## go vet ./...
	go vet ./...

test: ## go test ./...
	go test ./...

build:
	go build -o bin/svodka ./api/cmd/svodka
	go build -o bin/login ./api/cmd/login
	go build -o bin/eval ./api/cmd/eval
	go build -o bin/doctor ./api/cmd/doctor

run: ## go run svodka (требует M1)
	go run ./api/cmd/svodka

login: ## go run login (требует M2)
	go run ./api/cmd/login

doctor: ## check config, Telegram, chats and LLM key; sends nothing
	go run ./api/cmd/doctor
