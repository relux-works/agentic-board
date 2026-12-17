GO ?= go
HALIGWARD ?= haligward
AXILOOM ?= axiloom
MODULE := tools/agentic-board
BUILD_DIR ?= bin
FUZZTIME ?= 15s

.PHONY: build test vet fuzz mutate skill-check spec-sync

build:
	mkdir -p "$(BUILD_DIR)"
	cd "$(MODULE)" && $(GO) build -mod=readonly -o "$(abspath $(BUILD_DIR))/agentic-board" ./cmd/agentic-board
	cd "$(MODULE)" && $(GO) build -mod=readonly -o "$(abspath $(BUILD_DIR))/agentic-board-server" ./cmd/agentic-board-server

test:
	cd "$(MODULE)" && $(GO) test -mod=readonly -race -count=1 ./...

vet:
	cd "$(MODULE)" && $(GO) vet -mod=readonly ./...

fuzz:
	cd "$(MODULE)" && $(GO) test -mod=readonly -run=^$$ -fuzz=^FuzzValidateElementID$$ -fuzztime=$(FUZZTIME) ./internal/model
	cd "$(MODULE)" && $(GO) test -mod=readonly -run=^$$ -fuzz=^FuzzValidateResourceName$$ -fuzztime=$(FUZZTIME) ./internal/model
	cd "$(MODULE)" && $(GO) test -mod=readonly -run=^$$ -fuzz=^FuzzValidateLinkURI$$ -fuzztime=$(FUZZTIME) ./internal/model
	cd "$(MODULE)" && $(GO) test -mod=readonly -run=^$$ -fuzz=^FuzzValidateSnapshot$$ -fuzztime=$(FUZZTIME) ./internal/domain
	cd "$(MODULE)" && $(GO) test -mod=readonly -run=^$$ -fuzz=^FuzzDiscoverConfig$$ -fuzztime=$(FUZZTIME) ./internal/localfs
	cd "$(MODULE)" && $(GO) test -mod=readonly -run=^$$ -fuzz=^FuzzIfMatchAndWirePath$$ -fuzztime=$(FUZZTIME) ./internal/remote
	cd "$(MODULE)" && $(GO) test -mod=readonly -run=^$$ -fuzz=^FuzzAgentQueryDSL$$ -fuzztime=$(FUZZTIME) ./internal/agentapi
	cd "$(MODULE)" && $(GO) test -mod=readonly -run=^$$ -fuzz=^FuzzCLIParse$$ -fuzztime=$(FUZZTIME) ./internal/cli

mutate:
	cd "$(MODULE)" && $(GO) run -mod=readonly ./cmd/mutgate

skill-check:
	$(HALIGWARD) skill check .

spec-sync:
	$(AXILOOM) spec sync --commit
