# What CI runs (.github/workflows), and more. Plain `make` only builds; `make check` runs all that CI does but what needs other
# programs or a container, and `make help` lists all targets.

SHELL    := bash
GO       ?= go
GOLANGCI ?= github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
FUZZTIME ?= 30s
CROSS_OS ?= linux darwin freebsd netbsd openbsd
# Empty where neither git nor the archive says it, which leaves the version to what Go knows.
STAMP     = $(shell scripts/version.sh 2>/dev/null)
# COUNT=1 runs every test again. Without it, Go keeps the result of a test whose package and inputs have not changed.
COUNT    ?=
TESTFLAGS = $(if $(COUNT),-count=$(COUNT))
# JSONDIR=<dir> also keeps each run's events as go test -json in that directory, for their times. Call keep ends the
# command of go test: $(call keep,NAME) writes <dir>/NAME.json and shows the text.
JSONDIR  ?=
asjson   = $(if $(JSONDIR),-json)
keep     = $(if $(JSONDIR),| $(GO) run github.com/sineferro/libhootl/cmd/timings record $(JSONDIR)/$(1).json)
# What make profile runs, and where it puts the CPU profiles. PROFILE_BENCH=<packages> also profiles the benchmarks of those.
PROFILE       ?= ./...
PROFILE_BENCH ?=
PROFILEDIR    ?= local/profile

.PHONY: build test infiniband device repairs race fuzz fmt lint cross spdx generate generated reference check ibsim opensm test-image \
	test-image-names verdict dist clean help

## build: every package, and the program as ./flightpath
build:
	$(GO) build ./...
	$(GO) build -ldflags '-X main.stamped=$(STAMP)' -o ./flightpath .

# go test takes the profile of one package at a time. Each is named after its package, with __ for each slash.
## profile: a CPU profile of the tests of each package, and of the benchmarks of PROFILE_BENCH, into local/profile
.PHONY: profile
profile:
	@mkdir -p $(PROFILEDIR)/tests $(PROFILEDIR)/benchmarks; \
	module=$$($(GO) list -m) || exit 1; failed=""; \
	take() { kind=$$1; pkg=$$2; shift 2; name=$${pkg#"$$module"}; name=$${name#/}; name=$${name:-$${module##*/}}; \
		$(GO) test -count=1 "$$@" -cpuprofile $(PROFILEDIR)/$$kind/$${name//\//__}.pb.gz -o $(PROFILEDIR)/test.bin $$pkg || \
			failed="$$failed $$pkg"; }; \
	tested=$$($(GO) list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' $(PROFILE)) || exit 1; \
	for pkg in $$tested; do take tests $$pkg; done; \
	if [ -n "$(PROFILE_BENCH)" ]; then \
		measured=$$($(GO) list $(PROFILE_BENCH)) || exit 1; \
		for pkg in $$measured; do take benchmarks $$pkg -run '^$$' -bench .; done; \
	fi; \
	if [ -n "$$failed" ]; then echo "profile: failed:$$failed"; exit 1; fi

## test: every test. Those on real programs are skipped where the environment names none
test:
	set -o pipefail; $(GO) test $(asjson) $(TESTFLAGS) ./... $(call keep,test)

## infiniband: the tests on a real ibsim and OpenSM. docs/development.md has the variables
infiniband:
	for p in "$(FLIGHTPATH_IBSIM)" "$(FLIGHTPATH_UMAD2SIM)" "$(FLIGHTPATH_OPENSM)" "$(FLIGHTPATH_IBLINKINFO)" \
		"$(FLIGHTPATH_SMPQUERY)" "$(FLIGHTPATH_SAQUERY)"; do test -x "$$p" || exit 1; done
	set -o pipefail; $(GO) test $(asjson) -count=1 -v -run '^(TestInfiniband.*|TestServeOnRealPrograms|TestReal.*|TestLargeFabric|Test(Data|Links|Partitions|LongAnswer|List|AHang)OnTheRealPrograms)$$' \
		./internal/command ./internal/infiniband $(call keep,infiniband)

## device: a small Linux guest as a switch in a real QEMU. The script says what it needs; NOKVM=1 emulates
device:
	scripts/check-device.sh

## repairs: how often a proposed repair is larger than the damage, over 6000 random networks of each kind, as docs/math has it
repairs:
	FLIGHTPATH_REPAIRS=6000 $(GO) test -count=1 -v -timeout 60m -run '^TestRepairCounts$$' ./topology/report

## race: the same as test, under the race detector
race:
	set -o pipefail; $(GO) test -race $(asjson) $(TESTFLAGS) ./... $(call keep,race)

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

## spdx: every source file names its licence
spdx:
	$(GO) test -count=1 -run '^TestEveryFileNamesItsLicense$$' .

## generate: the code of nmx_c.proto
generate:
	scripts/generate.sh

## generated: fails where the generated code is not what nmx_c.proto gives. make generate writes the right one
generated:
	@new=$$(mktemp -d) && trap 'rm -rf -- "$$new"' EXIT && scripts/generate.sh "$$new" && \
		for f in nmx_c.pb.go nmx_c_grpc.pb.go; do diff -u "internal/nmxc/pb/$$f" "$$new/$$f" || exit 1; done

## reference: docs/reference, of the code. The tests fail where it is not what this writes
reference:
	$(GO) test -count=1 -run '^TestReference$$' ./internal/command ./internal/api ./internal/nmxc ./internal/ufm -update

## ibsim: ibsim with the patches of third-party/ibsim. The script says what it needs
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

## check: all that CI runs but what needs other programs or a container, with no test result from the cache
check: COUNT := 1
check: build lint cross test-image-names generated test race dist
	@echo 'check: passed. CI also runs, and this did not:'
	@echo '  make ibsim infiniband  needs OpenSM and the libraries of ibsim'
	@echo '  make device            needs mtools, and fetches QEMU and a small guest'
	@echo '  make test-image        needs docker or nerdctl'
	@echo '  make profile           measures where the CPU time of the tests goes, and judges nothing'
	@echo '  integration.yml        needs checkouts of parliament and cuckoo:'
	@echo '                         scripts/check-parliament.sh, scripts/check-cuckoo.sh'

## test-image-names: the script that says which release the image tag latest is of
test-image-names:
	scripts/test-image-names.sh

## verdict: fail unless each word of RESULTS is success. The job "ci" judges the other jobs so
verdict:
	@[ -n "$$RESULTS" ] || { echo 'verdict: RESULTS is empty'; exit 1; }
	@for r in $$RESULTS; do [ "$$r" = success ] || { echo "a run ended $$r"; exit 1; }; done

## clean: remove the built binary and the test cache
clean:
	$(GO) clean .
	$(GO) clean -testcache

## help: list targets
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/^## //'
