ifneq (,$(wildcard .env.example))
	include .env.example
endif
ifneq (,$(wildcard .env))
	include .env
endif
export

COVER_PKGS := ./internal/usecase/...,./internal/domain/...
PROTOC_INCLUDE ?= /usr/include

.PHONY: run build test test-integration lint generate generate-proto migrate migrate-down migrate-reset

run:
	go run ./cmd/service

build:
	go build -ldflags "-X github.com/ArtemIushin123/template/internal/container.version=$(shell git describe --tags --always)" -o bin/trip-service ./cmd/service

test:
	go test -race -count=1 -coverpkg=$(COVER_PKGS) -coverprofile=coverage.out ./...
	@echo "Покрытие usecase + domain:"
	@go tool cover -func=coverage.out | tail -n 1

test-integration:
	go test -race -count=1 -tags=integration ./...

lint:
	golangci-lint run ./...

generate: generate-proto
	go tool oapi-codegen \
		-generate types,chi-server \
		-include-operation-ids createTrip,getTrip,finishTrip,createTripPosition,listTripPositions,health,ready \
		-package api \
		-o internal/generated/api.gen.go \
		contracts/openapi/trip-service.openapi.yaml
	go generate ./...

generate-proto:
	mkdir -p bin internal/generated
	go build -o bin/protoc-gen-go google.golang.org/protobuf/cmd/protoc-gen-go
	go build -o bin/protoc-gen-go-grpc google.golang.org/grpc/cmd/protoc-gen-go-grpc
	protoc -I contracts/proto -I "$(PROTOC_INCLUDE)" \
		--plugin=protoc-gen-go=bin/protoc-gen-go \
		--plugin=protoc-gen-go-grpc=bin/protoc-gen-go-grpc \
		--go_out=internal/generated --go_opt=paths=source_relative \
		--go-grpc_out=internal/generated --go-grpc_opt=paths=source_relative \
		--go_opt=Mpush/v1/push.proto=github.com/ArtemIushin123/template/internal/generated/push/v1 \
		--go-grpc_opt=Mpush/v1/push.proto=github.com/ArtemIushin123/template/internal/generated/push/v1 \
		contracts/proto/trip/v1/trip_service.proto contracts/proto/push/v1/push.proto

migrate:
	go tool goose -dir migrations postgres "$(DATABASE_URL)" up

migrate-down:
	go tool goose -dir migrations postgres "$(DATABASE_URL)" down

migrate-reset:
	go tool goose -dir migrations postgres "$(DATABASE_URL)" reset
