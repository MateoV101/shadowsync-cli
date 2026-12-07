VERSION     ?= $(shell cat VERSION)
LDFLAGS     := -s -w -X main.version=$(VERSION)
TOOLS       := $(CURDIR)/.bin
LINT        ?= $(shell command -v golangci-lint 2>/dev/null || echo $(TOOLS)/golangci-lint)
GOVULNCHECK ?= $(shell command -v govulncheck 2>/dev/null || echo $(TOOLS)/govulncheck)
GOOSES      := darwin linux windows
MODULES     := . test/e2e
OUT         ?= bin/ss
COVERDIR    := $(CURDIR)/.cover

export SS_TEST_DATABASE_URL ?= postgres://ss:ss@127.0.0.1:55432/ss?sslmode=disable

SANDBOX = d=$$(mktemp -d) && mkdir -p "$$d/home" && \
	export HOME="$$d/home" SS_HOME="$$d/ss" SS_VAULTS_DIR="$$d/vaults" SS_NO_LAUNCH=1 &&

.PHONY: notices release-local all build install test-db test e2e live-agents race cover cover-e2e lint vet vuln fmt gen sync-plugin check-plugin contract cross tidy tools ci
all: vet test lint

test-db:      ; docker compose -f ../shadowsync-server/deploy/docker-compose.test.yml up -d --wait pg-test
build:        ; go build -trimpath -ldflags '$(LDFLAGS)' -o $(OUT) ./cmd/ss
install:      ; go install -trimpath -ldflags '$(LDFLAGS)' ./cmd/ss
test:         ; @$(SANDBOX) go test ./...
e2e:          ; @$(SANDBOX) cd test/e2e && go test -count=1 ./...
AGENTS      ?= claude,codex
live-agents:  ; cd test/e2e && SS_LIVE_AGENTS=$(AGENTS) go test -count=1 -v -timeout 15m -run '^TestLive' ./...
race:         ; @$(SANDBOX) go test -race -count=1 ./... && cd test/e2e && go test -race -count=1 ./...
cover:        ; @$(SANDBOX) go test -coverpkg=./... -coverprofile=cover.out ./... && go tool cover -func=cover.out | tail -1
cover-e2e:
	@mkdir -p $(COVERDIR)
	@$(SANDBOX) cd test/e2e && SS_E2E_COVERDIR=$(COVERDIR) go test -count=1 ./...
	go tool covdata percent -i=$(COVERDIR)
vet:
	@for m in $(MODULES); do for os in $(GOOSES); do echo "go vet $$m ($$os)"; (cd $$m && GOOS=$$os go vet ./...) || exit 1; done; done
lint:
	@for m in $(MODULES); do for os in $(GOOSES); do echo "golangci-lint $$m ($$os)"; (cd $$m && GOOS=$$os $(LINT) run --config $(CURDIR)/.golangci.yml ./...) || exit 1; done; done
vuln:         ; $(GOVULNCHECK) ./...
fmt:          ; $(LINT) fmt ./... && cd test/e2e && $(LINT) fmt --config $(CURDIR)/.golangci.yml ./...
gen:          ; go generate ./...
tidy:         ; go mod tidy && cd test/e2e && go mod tidy
sync-plugin:  ; scripts/sync-plugin.sh
check-plugin: ; scripts/sync-plugin.sh --check
notices:      ; go build -trimpath -o .bin/ss-notices ./cmd/ss && python3 scripts/third-party-notices.py .bin/ss-notices THIRD_PARTY_NOTICES "ss (shadowsync-cli)" "Simple Icons and Octicons (architecture diagram in docs/images)=scripts/diagram-icons-notice.txt" && rm -f .bin/ss-notices
contract:
	cmp ../shadowsync-server/internal/pathnorm/pathnorm.go      internal/pathnorm/pathnorm.go
	cmp ../shadowsync-server/internal/pathnorm/pathnorm_test.go internal/pathnorm/pathnorm_test.go
cross:
	@for t in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64 windows/arm64; do \
		echo "build $$t"; CGO_ENABLED=0 GOOS=$${t%/*} GOARCH=$${t#*/} go build -o /dev/null ./cmd/ss || exit 1; done
ci: vet test e2e lint check-plugin contract cross

release-local: ; scripts/release.sh $(VERSION)

tools:
	CGO_ENABLED=0 GOBIN=$(TOOLS) go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
	GOBIN=$(TOOLS) go install golang.org/x/vuln/cmd/govulncheck@v1.10.0
