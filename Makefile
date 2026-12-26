# Local targets that mirror CI (.github/workflows). Plain `make` only builds; `make check` runs the checks that need nothing else,
# and `make help` lists all targets.

SHELL    := bash
GO       ?= go
GOLANGCI ?= github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
FUZZTIME ?= 30s
CROSS_OS ?= linux darwin freebsd netbsd openbsd
# Empty where neither git nor the archive says it, which leaves the version to what Go knows.
STAMP     = $(shell scripts/version.sh 2>/dev/null)

.PHONY: build test infiniband repairs race fuzz fmt lint cross spdx generate generated reference check ibsim opensm test-image \
	dist clean help

## build: every package, and the program as ./flightpath
build:
	$(GO) build ./...
	$(GO) build -ldflags '-X github.com/sineferro/flightpath/program.stamped=$(STAMP)' -o ./flightpath .

## test: every test. Those on real programs are skipped where the environment names none
test:
	$(GO) test ./...

## infiniband: the tests on a real ibsim and OpenSM. docs/development.md has the variables
infiniband:
	for p in "$(FLIGHTPATH_IBSIM)" "$(FLIGHTPATH_UMAD2SIM)" "$(FLIGHTPATH_OPENSM)" "$(FLIGHTPATH_IBLINKINFO)" \
		"$(FLIGHTPATH_SMPQUERY)" "$(FLIGHTPATH_SAQUERY)"; do test -x "$$p" || exit 1; done
	$(GO) test -count=1 -v -run '^(TestInfiniband.*|TestServeOnRealPrograms|TestReal.*|TestLargeFabric|Test(Data|Links|Partitions|LongAnswer|List|AHang)OnTheRealPrograms)$$' \
		./internal/command ./internal/infiniband

## repairs: how often a proposed repair is larger than the damage, over 6000 random networks of each kind, as docs/math has it
repairs:
	FLIGHTPATH_REPAIRS=6000 $(GO) test -count=1 -v -timeout 60m -run '^TestRepairCounts$$' ./topology/report

## race: the same as test, under the race detector
race:
	$(GO) test -race ./...

## fuzz: run each fuzz target for FUZZTIME (default 30s); test runs only their seeds
fuzz:
	@failed=""; pkgs=$$($(GO) list ./...) || exit 1; for pkg in $$pkgs; do \
		list=$$($(GO) test -list '^Fuzz' $$pkg) || { echo "fuzz: cannot list $$pkg"; exit 1; }; \
		for target in $$(grep '^Fuzz' <<<"$$list" || true); do \
			echo "$$pkg $$target"; \
			$(GO) test -run '^$$' -fuzz "^$$target$$" -fuzztime $(FUZZTIME) $$pkg || failed="$$failed $$pkg.$$target"; \
		done; \
	done; \
	if [ -n "$$failed" ]; then echo "fuzz failures:$$failed"; exit 1; fi

## fmt: rewrite files with the configured formatters (gofmt)
fmt:
	$(GO) run $(GOLANGCI) fmt

## lint: gofmt, go mod tidy, go vet and golangci-lint (.golangci.yml)
lint:
	test -z "$$(gofmt -l .)"
	$(GO) mod tidy -diff
	$(GO) vet ./...
	$(GO) run $(GOLANGCI) run

## cross: every package builds and vets, tests included, on each unix of CROSS_OS
cross:
	@set -e; for os in $(CROSS_OS); do echo "cross: $$os"; export GOOS=$$os GOARCH=amd64; \
		$(GO) build ./...; $(GO) vet ./...; done

## spdx: every .go file and script has its SPDX line
spdx:
	scripts/check-spdx.sh

## generate: the code of nmx_c.proto
generate:
	scripts/generate.sh

## generated: fails where the generated code in git is not what nmx_c.proto gives, and leaves the right one in its place
generated: generate
	git diff --exit-code -- internal/nmxc/pb

## reference: docs/reference, of the code. The tests fail where it is not what this writes
reference:
	$(GO) test -count=1 -run '^TestReference$$' ./internal/command ./internal/api ./internal/nmxc ./internal/ufm -update

## ibsim: ibsim with the patches of third_party/ibsim. The script says what it needs
ibsim:
	scripts/build-ibsim.sh local/ibsim

## opensm: the routes that a real OpenSM gives networks on ibsim, instead of those kept in testdata
opensm:
	for p in "$(FLIGHTPATH_IBSIM)" "$(FLIGHTPATH_UMAD2SIM)" "$(FLIGHTPATH_OPENSM)" "$(FLIGHTPATH_IBNETDISCOVER)" \
		"$(FLIGHTPATH_SAQUERY)"; do test -x "$$p" || exit 1; done
	$(GO) test -count=1 -v -run TestOpenSM ./topology/routes

## test-image: build the image and try it. It needs BuildKit, by docker or nerdctl
test-image:
	scripts/test-image.sh

## dist: the program for each system that a release has, and the licences, into local/dist
dist:
	scripts/build-release.sh local/dist

## check: the checks that need nothing else
check: build lint cross spdx generated test race

## clean: remove the built binary and the test cache
clean:
	$(GO) clean .
	$(GO) clean -testcache

## help: list targets
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/^## //'
