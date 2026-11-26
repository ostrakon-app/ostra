.PHONY: build-cli test gen-client help

BINDIR := ./bin

.DEFAULT_GOAL := help

help: ## Show this help
	@echo "ostra"
	@echo ""
	@grep -hE '^[a-zA-Z_-]+:.*## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*## "}; {printf "  %-20s %s\n", $$1, $$2}'

build-cli: ## Build the ostra CLI binary (plus the deprecated bctl alias)
	@go build -o $(BINDIR)/ostra -ldflags "\
		-X main.Version=$$(git describe --tags --always --dirty 2>/dev/null || echo dev) \
		-X main.Commit=$$(git rev-parse HEAD 2>/dev/null || echo unknown) \
		-X main.BuildDate=$$(date -u +%Y-%m-%dT%H:%M:%SZ)" ./cmd/ostra
	@ln -sf ostra $(BINDIR)/bctl

test: ## Run all tests
	@go test ./...

# The client (internal/apiclient) is generated from openapi.json, a copy of docs/openapi.json of
# the ostrakon repo (openapi-contract.yml fails when it drifts from the latest ostrakon tag).
# swag emits OpenAPI 2.0 and oapi-codegen needs 3.x, so tools/swagger2openapi converts on the fly.
# Generated code is committed. Needs network access (go run downloads oapi-codegen).
OAPI_CODEGEN_VERSION := v2.8.2
gen-client: ## Regenerate the API client from openapi.json
	@tmp=$$(mktemp) && trap "rm -f $$tmp" EXIT && \
		(cd tools/swagger2openapi && go run . < ../../openapi.json) > $$tmp && \
		go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@$(OAPI_CODEGEN_VERSION) -config oapi-codegen.yaml $$tmp
