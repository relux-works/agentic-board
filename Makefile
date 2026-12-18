GO ?= go
HALIGWARD ?= haligward
-include Makefile.local
MODULE := tools/agentic-board
BUILD_DIR ?= bin
FUZZTIME ?= 15s
VERSION ?= $(shell tag=$$(git describe --tags --exact-match 2>/dev/null || true); sha=$$(git rev-parse --short=12 HEAD 2>/dev/null || true); dirty=$$(git status --porcelain 2>/dev/null | head -n 1); suf=""; if [ -n "$$dirty" ]; then suf="-dirty"; fi; if [ -n "$$tag" ]; then echo "$$tag$$suf"; elif [ -n "$$sha" ]; then echo "0.2.0+$$sha$$suf"; else echo "dev"; fi)
LDFLAGS := -ldflags "-X main.commit=$(VERSION)"

.PHONY: build test vet fuzz mutate skill-check spec-sync

build:
	mkdir -p "$(BUILD_DIR)"
	cd "$(MODULE)" && $(GO) build -mod=readonly $(LDFLAGS) -o "$(abspath $(BUILD_DIR))/agentic-board" ./cmd/agentic-board
	cd "$(MODULE)" && $(GO) build -mod=readonly $(LDFLAGS) -o "$(abspath $(BUILD_DIR))/agentic-board-server" ./cmd/agentic-board-server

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
ifeq ($(strip $(SPEC_SYNC_CMD)),)
	@echo "error: SPEC_SYNC_CMD is not set (define in environment or gitignored Makefile.local)" >&2
	@exit 2
else
	@$(SPEC_SYNC_CMD)
endif
