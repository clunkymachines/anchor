VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
VERSION_LDFLAGS = -X anchor/internal/buildinfo.Version=$(VERSION)

.PHONY: build run test version e2e e2e-explore

build:
	mkdir -p build
	go build -trimpath -ldflags "$(VERSION_LDFLAGS)" -o build/anchor .
	go build -trimpath -ldflags "$(VERSION_LDFLAGS)" -o build/coap-frontend ./cmd/coap-frontend
	go build -trimpath -ldflags "$(VERSION_LDFLAGS)" -o build/fleet-sim ./cmd/fleet-sim

run:
	go run -ldflags "$(VERSION_LDFLAGS)" .

test:
	go test ./...

# End-to-end tests, see e2e/SCENARIOS.md. Example: make e2e E2E_ARGS='-g COAP-1'
e2e: e2e/node_modules
	cd e2e && npx playwright test $(E2E_ARGS)

# A private Anchor with sample devices, to explore by hand.
e2e-explore: e2e/node_modules
	node e2e/support/explore.js

e2e/node_modules: e2e/package-lock.json
	cd e2e && npm ci --no-audit --no-fund
	touch e2e/node_modules

version:
	@echo $(VERSION)
