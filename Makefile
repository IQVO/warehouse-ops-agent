# warehouse-ops-agent — local quality gate.
#
# Mirrors the sensors the five sibling bounded-context repos run (see
# fulfillment-execution/Makefile, the pilot). `make check` is the fast
# self-correction loop; `make check-all` is the fuller pre-push gate.

GOLANGCI_LINT_VERSION := v2.13.1
COVERAGE_THRESHOLD    := 90
COVERPKG              := ./internal/domain/...,./internal/application/...,./internal/adapters/inbound/...

.PHONY: help build vet fmt fmt-check lint test integration coverage bdd evals model-evals arch-test mutation-fast vuln api-lint check check-all

help: ## Show the available targets
	@echo "warehouse-ops-agent — make targets"
	@echo ""
	@echo "  help          Print this message (default target)"
	@echo "  build         go build ./..."
	@echo "  vet           go vet ./..."
	@echo "  fmt           gofmt -w . (formats in place)"
	@echo "  fmt-check     Fail if any file is not gofmt-clean"
	@echo "  lint          golangci-lint run ./... (pinned $(GOLANGCI_LINT_VERSION) in CI)"
	@echo "  test          go test ./... -race"
	@echo "  coverage      Coverage run + $(COVERAGE_THRESHOLD)% gate (same command as CI)"
	@echo "  bdd           go test ./... -run TestFeatures -v — godog/Gherkin acceptance suite (features/)"
	@echo "  evals         Deterministic reasoner evals (tool selection, prompt injection, case corpus) — CI evals-tests"
	@echo "  model-evals   Nightly real-model evaluation (needs ANTHROPIC_API_KEY; costs tokens; never in PR CI)"
	@echo "  arch-test     Hexagonal architecture fitness tests (arch-go) + zero-write guardrail"
	@echo "  mutation-fast gremlins per domain package (see .gremlins.yaml, MUTATION.md) — CI's blocking mutation job"
	@echo "  vuln          govulncheck ./..."
	@echo "  prop           property tests (rapid) at 1000 checks per property"
	@echo "  fuzz-smoke     every Fuzz* target for $(FUZZTIME) each (CI prop-fuzz job; not in check)"
	@echo "  api-lint      Spectral over apis/openapi.yaml (same ruleset and severity as CI's api-lint job)"
	@echo "  check         FAST pre-commit bundle: fmt-check vet build lint test"
	@echo "  check-all     check + coverage arch-test bdd (pre-push gate)"
	@echo ""
	@echo "  Hooks: run 'lefthook install' once to activate the pre-commit/pre-push hooks."

build: ## go build ./...
	go build ./...

vet: ## go vet ./...
	go vet ./...

fmt: ## Format the tree in place
	gofmt -w .

fmt-check: ## Fail if the tree is not gofmt-clean
	@out=$$(gofmt -l .); \
	if [ -n "$$out" ]; then \
		echo "gofmt: the following files are not formatted:"; \
		echo "$$out"; \
		echo "run 'make fmt' to fix"; \
		exit 1; \
	fi; \
	echo "gofmt: clean"

lint: ## golangci-lint run ./...
	@if ! command -v golangci-lint >/dev/null 2>&1; then \
		echo "golangci-lint is not installed."; \
		echo "install the version CI pins with:"; \
		echo "  go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)"; \
		exit 1; \
	fi
	golangci-lint run ./...

test: ## Unit tests (no DB, no live MCP servers — see arch-test)
	go test ./... -race

integration: ## Integration tests (real MCP Streamable HTTP wire; -tags=integration)
	go test -tags=integration ./... -race -count=1

# The ONLY definition of the coverage scope and gate: CI's `test` job runs
# `make coverage` (gap 16d), and repo_lint R11 fails any workflow that runs
# `go test -coverpkg=...` itself, so the package set cannot drift again.
coverage: ## Coverage run plus the CI coverage gate (CI runs this target)
	go test ./... -race -coverprofile=coverage.out -coverpkg=$(COVERPKG)
	@COVERAGE=$$(go tool cover -func=coverage.out | awk '/^total:/ {print $$3}' | tr -d '%'); \
	echo "Coverage: $${COVERAGE}% (gate: $(COVERAGE_THRESHOLD)%, scope: $(COVERPKG))"; \
	if [ -n "$$GITHUB_STEP_SUMMARY" ]; then \
		echo "### Coverage: $${COVERAGE}% (gate: $(COVERAGE_THRESHOLD)%, scope: \`$(COVERPKG)\`)" >> "$$GITHUB_STEP_SUMMARY"; \
	fi; \
	if awk -v c="$$COVERAGE" -v t="$(COVERAGE_THRESHOLD)" 'BEGIN { exit !(c < t) }'; then \
		echo "::error::coverage $${COVERAGE}% is below the $(COVERAGE_THRESHOLD)% gate"; \
		exit 1; \
	fi

arch-test: ## Architecture fitness tests
	go test ./internal/architecture/... -v

bdd: ## godog/Gherkin acceptance suite over the real router (features/, ADR 0022)
	go test ./... -run TestFeatures -v

evals: ## Deterministic reasoner evals: tool-selection, prompt-injection suite, case corpus and harness dry run (CI evals-tests)
	go test ./internal/adapters/outbound/mcpclient/... -race -run '^TestAgentEval' -v
	go vet -tags modeleval ./evals/...
	go test ./evals/... -race -count=1 -v

# The nightly real-model evaluation (ADR 0039, .github/workflows/model-evals.yml).
# Calls the REAL Anthropic Messages API: needs ANTHROPIC_API_KEY (the test fails
# without it), costs money (see docs/docs/development/evaluation.md). Never part
# of check/check-all or any PR job. MODEL_EVALS_OUT (default evals/out) receives
# report.json and report.md.
model-evals: ## Nightly real-model evaluation (needs ANTHROPIC_API_KEY; costs tokens)
	cd evals && go test -tags modeleval -run '^TestModelEval$$' -count=1 -parallel 4 -timeout 28m -v .

# Every domain package, measured on its own against the .gremlins.yaml thresholds: an
# aggregate run over ./internal/domain lets a strong package hide a weak one. A new
# package under internal/domain/ is gated automatically. MUTATION.md has the numbers.
MUTATION_FAST_PKGS := $(sort $(wildcard ./internal/domain/*/))

mutation-fast: ## Mutation testing, one gremlins run per domain package (see .gremlins.yaml, MUTATION.md)
	@if ! command -v gremlins >/dev/null 2>&1; then \
		echo "gremlins is not installed."; \
		echo "install the version CI pins with:"; \
		echo "  go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.6.0"; \
		exit 1; \
	fi
	@for p in $(MUTATION_FAST_PKGS); do \
		echo "== gremlins unleash $$p"; \
		gremlins unleash "$$p" --workers 1 --timeout-coefficient 30 || exit 1; \
	done

vuln: ## Known CVEs in the dependency graph and the Go stdlib
	@if ! command -v govulncheck >/dev/null 2>&1; then \
		echo "govulncheck is not installed."; \
		echo "install it with:"; \
		echo "  go install golang.org/x/vuln/cmd/govulncheck@v1.10.0"; \
		exit 1; \
	fi
	govulncheck ./...

api-lint: ## Spectral over apis/openapi.yaml (same command as CI's api-lint job)
	@if ! command -v spectral >/dev/null 2>&1; then \
		echo "spectral is not installed."; \
		echo "install it with:"; \
		echo "  npm install -g @stoplight/spectral-cli"; \
		exit 1; \
	fi
	spectral lint apis/openapi.yaml --ruleset .spectral.yaml --fail-severity=warn

# --- property-based and fuzz tests (harness-template v4, fleet rule property-and-fuzz-testing) ---------
# Property tests use pgregory.net/rapid (`rapid.Check`, `rapid.T.Repeat`); fuzz tests are native Go `Fuzz*`.
# Both already run under `make test` (rapid at its default 100 checks, fuzz targets on their committed seed
# corpus), so these two targets only turn the volume up.
FUZZTIME ?= 10s
prop: ## property tests at 1000 checks per property (only the packages that import rapid)
	GO=$(GO) ./scripts/prop.sh 1000

fuzz-smoke: ## every Fuzz* target for $(FUZZTIME) each (the CI prop-fuzz job and the nightly run this)
	GO=$(GO) ./scripts/fuzz-smoke.sh $(FUZZTIME)

check: fmt-check vet build lint test ## Fast pre-commit bundle
	@echo "check: OK"

check-all: check coverage arch-test bdd ## Fuller pre-push gate
	@echo "check-all: OK"

# --- agent harness (harness-template v3) -----------------------------------
.PHONY: check-fast guide-lint harness-test
# Fast local gate used by the agent Stop hook: format, vet, fitness tests, and the tests of
# the packages changed vs HEAD. The full gate stays `make check` / `make check-all`.
check-fast: fmt-check vet arch-test
	@pkgs="$$(python3 scripts/harness/hook.py changed-pkgs)"; \
	if [ -n "$$pkgs" ]; then go test $$pkgs; else echo "check-fast: no changed Go packages"; fi

guide-lint: ## lint agent guides: skills load, references resolve, context budget
	python3 scripts/harness/guide_lint.py

harness-test: ## unit-test the agent hooks (pre/post/stop)
	python3 scripts/harness/test_hook.py
	python3 scripts/harness/test_red_issue.py
