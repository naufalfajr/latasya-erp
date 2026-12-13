.PHONY: dev run run-bot mcp-tools build build-linux css css-watch clean test ci

# Tailwind standalone CLI
TAILWIND := ./bin/tailwindcss

# Pinned CSS toolchain versions — keep in sync with .github/workflows/deploy.yml
TAILWIND_VERSION := v4.3.3

$(TAILWIND):
	@mkdir -p bin
	@echo "Downloading Tailwind CSS standalone CLI..."
	@curl -fsSL --retry 3 https://github.com/tailwindlabs/tailwindcss/releases/download/$(TAILWIND_VERSION)/tailwindcss-macos-arm64 -o $(TAILWIND)
	@chmod +x $(TAILWIND)

# Build CSS
css: $(TAILWIND)
	$(TAILWIND) -i static/css/input.css -o static/css/app.css --minify

# Watch CSS for development
css-watch: $(TAILWIND)
	$(TAILWIND) -i static/css/input.css -o static/css/app.css --watch

# Run in development mode
run:
	DEV_MODE=true go run ./cmd/server

# Run the Telegram bot against the local server (needs TELEGRAM_BOT_TOKEN)
run-bot:
	go run ./cmd/telegram-bot

# Regenerate the MCP tool table from the OpenAPI spec
mcp-tools:
	go run ./cmd/mcp-gen api/openapi.yaml internal/mcptools/tools_gen.go
	gofmt -w internal/mcptools/tools_gen.go

# Build identity, surfaced at /healthz. CI overrides with the commit SHA;
# local builds stay "dev".
VERSION ?= dev
LDFLAGS := -X main.version=$(VERSION)

# Build production binary (host OS/arch)
build: css
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o latasya-erp ./cmd/server

# Cross-compile for the Linux VPS (amd64 by default; override with GOARCH=arm64)
GOARCH ?= amd64
build-linux: css
	GOOS=linux GOARCH=$(GOARCH) CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o latasya-erp ./cmd/server

# Run tests
test:
	go test ./... -v

# Clean build artifacts
clean:
	rm -f latasya-erp
	rm -f static/css/app.css

# Pinned CI tool versions — keep in sync with .github/workflows/ci.yml
STATICCHECK_VERSION := v0.8.2
GOVULNCHECK_VERSION := v1.3.0

# Run every check CI runs; stops at the first failure
ci:
	@test -z "$$(gofmt -l .)" || { echo "gofmt needed on:"; gofmt -l .; exit 1; }
	go vet ./...
	go run honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION) ./...
	go build ./...
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...
	go test -race -timeout=10m ./...
	@tmp=$$(mktemp -d) && trap 'rm -rf "$$tmp"' EXIT && \
		go run ./cmd/mcp-gen api/openapi.yaml "$$tmp/tools_gen.go" && \
		gofmt -w "$$tmp/tools_gen.go" && \
		cmp -s "$$tmp/tools_gen.go" internal/mcptools/tools_gen.go || \
		{ echo "internal/mcptools/tools_gen.go is stale: run 'make mcp-tools'"; exit 1; }
