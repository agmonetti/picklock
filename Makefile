BINARY     := picklock
MCP_BINARY := picklock-mcp
PKG        := ./cmd/picklock
MCP_PKG    := ./cmd/picklock-mcp
VERSION    ?= dev
LDFLAGS    := -X github.com/agmonetti/picklock/internal/version.Version=$(VERSION)
PLATFORMS  := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64

SHELL := /bin/bash

.PHONY: build build-mcp dist release test lint clean demo demo-pg demo-mysql demo-maria demo-mssql demo-mongo demo-redis demo-cassandra demo-neo4j demo-all

build:
	go build -ldflags "$(LDFLAGS)" -o bin/$(BINARY) $(PKG)

build-mcp:
	go build -ldflags "$(LDFLAGS)" -o bin/$(MCP_BINARY) $(MCP_PKG)

# Network engine tests are skipped without env vars. See README.
test:
	go test ./...

lint:
	go vet ./...

# Creates the example database. Without a target it seeds SQLite (demo.db, no
# server needed); the network engines need their server running first
# (docker compose up -d). Usage: make demo && ./bin/picklock
demo:
	go run ./cmd/demo

demo-pg:
	go run ./cmd/demo --postgres

demo-mysql:
	go run ./cmd/demo --mysql

demo-maria:
	go run ./cmd/demo --mariadb

demo-mssql:
	go run ./cmd/demo --mssql

demo-mongo:
	go run ./cmd/demo --mongo

demo-redis:
	go run ./cmd/demo --redis

demo-cassandra:
	go run ./cmd/demo --cassandra

demo-neo4j:
	go run ./cmd/demo --neo4j

demo-all:
	go run ./cmd/demo --all

clean:
	rm -rf bin dist

# Cross-compile all release binaries and generate dist/SHA256SUMS.
#
# The SQLite driver is modernc.org/sqlite (pure Go), so cross-compiling works
# with CGO_ENABLED=0 on all platforms, no gcc required.
dist:
	@rm -rf dist && mkdir -p dist
	@set -e; for t in $(PLATFORMS); do \
	    os=$${t%/*}; arch=$${t#*/}; ext=""; \
	    [ "$$os" = "windows" ] && ext=".exe"; \
	    GOOS=$$os GOARCH=$$arch CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o "dist/$(BINARY)-$$os-$$arch$$ext" $(PKG); \
	done
	@cd dist && sha256sum $(BINARY)-* > SHA256SUMS && cat SHA256SUMS

# Validate, confirm and tag a release; CI builds and publishes dist/* + SHA256SUMS.
# Usage: make release VERSION=v0.4.2
release:
	@bash scripts/release.sh "$(VERSION)"
