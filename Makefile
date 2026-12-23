GOLANGCI_LINT := github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
GO_ARCH_LINT := github.com/fe3dback/go-arch-lint@v1.19.2
GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.11.0
# zizmor 1.33.1, the static analysis of the GitHub workflows, by digest.
ZIZMOR := ghcr.io/zizmorcore/zizmor@sha256:ecd3ffe6158de1322e05a044ed43749bee12b1dccb7e1a7859bc6ac4b2a1c516
GOFUMPT := mvdan.cc/gofumpt@v0.12.0
# The version of the gateway: the root VERSION file, the only source (no Node needed).
VERSION := $(strip $(shell cat VERSION 2>/dev/null))

# One guard for every target that stamps the version into a binary or an image.
.PHONY: check-version
check-version:
	@echo '$(VERSION)' | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$$' || { echo "check-version: VERSION must hold MAJOR.MINOR.PATCH, got '$(VERSION)'"; exit 1; }

.PHONY: go-vuln workflow-audit native-libs native-model go-test-onnx go-vet-onnx go-lint-onnx go-verify-onnx compat compat-ee compat-selfcheck compat-schemas compat-reference print-reference-image compat-image compat-image-ee compat-reference-run load-compare e2e-flows helm-lint helm-smoke go-lint go-lint-new go-fmt-check go-arch-lint go-cover go-verify go-test-int go-build go-build-ee go-build-cli cli-dist print-go-arch-lint print-golangci-lint code-runner-image code-runner-notices code-runner-keys code-runner-verify code-runner-test-linux code-runner-syscalls code-runner-conformance

go-lint:
	go run $(GOLANGCI_LINT) run

go-lint-new:
	go run $(GOLANGCI_LINT) run --new-from-rev=HEAD

go-fmt-check:
	@out="$$(go run $(GOFUMPT) -l .)"; \
	if [ -n "$$out" ]; then echo "gofumpt: needs formatting:"; echo "$$out"; exit 1; fi

# Known vulnerabilities the code can reach, in the Go standard library and the modules. Needs the
# network (vuln.go.dev), so it is not part of go-verify.
go-vuln:
	go run $(GOVULNCHECK) ./...

# The workflows and dependabot.yml (injection, leaked credentials, unpinned actions, caches).
workflow-audit:
	docker run --rm -v "$(CURDIR)/.github:/repo/.github:ro" $(ZIZMOR) --offline /repo/.github

go-arch-lint:
	go run $(GO_ARCH_LINT) check

# The pinned tool references above are the only place the versions live; internal/archtest
# reads them through these targets.
print-go-arch-lint:
	@echo $(GO_ARCH_LINT)

print-golangci-lint:
	@echo $(GOLANGCI_LINT)

# The compat suite is built with -tags compat so that lint and vet see it; its tests need Docker
# and minutes, so go-verify does not run them (make compat does).
#
# Integration tests (build tag integration) start a real Postgres through testcontainers and need
# Docker, like `pnpm test:int`. They are vetted and linted with the tag (.golangci.yml build-tags)
# and run by go-test-int, which go-verify includes.
# The coverage gate: domain and app of every module cover at least 90 % of their statements, per
# package, measured by the unit tests alone (no build tags, no Docker; integration tests do not
# count); the enterprise edition's modules (ee/modules/*, GatedEEModules) likewise; every package of
# the client CLI (cmd/skills-registry/internal/*, GatedCLIPackages) at least 85 %.
# internal/archtest/cmd/covergate lists the expected packages itself and fails for a
# missing or empty one. The unit tests run with coverage here, which go test ./... cannot reuse
# (different flags, different cache entry): about 7 s.
go-cover:
	@profile="$$(mktemp)"; trap 'rm -f "$$profile" "$$profile.log"' EXIT; \
	go test -count=1 -coverprofile="$$profile" ./internal/modules/*/domain ./internal/modules/*/app $(addprefix ./,$(addsuffix /...,$(wildcard ee/modules/*/domain ee/modules/*/app))) ./cmd/skills-registry/internal/... >"$$profile.log" 2>&1 || { grep -vE '^ok |no test files' "$$profile.log"; echo "go-cover: unit tests failed (run go test ./internal/modules/... ./cmd/skills-registry/...)"; exit 1; }; \
	go run ./internal/archtest/cmd/covergate -profile "$$profile" -root .

go-verify: go-lint go-arch-lint go-cover
	go vet ./...
	# The client CLI is shipped for Windows and macOS too: vet it for both.
	GOOS=windows GOARCH=amd64 go vet ./cmd/skills-registry/...
	GOOS=darwin GOARCH=arm64 go vet ./cmd/skills-registry/...
	go vet -tags integration ./...
	go vet -tags compat ./...
	go vet -tags "compat selfcheck" ./compat/selfcheck/
	go vet -tags "compat load" ./compat/
	go vet -tags "compat e2e" ./compat/e2e/
	go test -tags "compat e2e" -count=1 -run '^(TestControl(Refuses|Echo)|TestPlaywrightArgs)' ./compat/e2e/
	# Docker-free tests of the suite itself (none boots a stack; they pass with the Docker socket
	# unreachable). A test that needs no Docker is added here by name.
	go test -tags compat -count=1 -run '^(TestAppArgsGiveOnlyTheAppTheEgressTrapAsResolver|TestAppArgsPublishTheContainerPortAndKeepFileContentOffTheCommandLine|TestAppArgsPublishTheExtraPortsOnTheLoopback|TestAppEnvReadsTheEnvironment|TestCheckUpdate|TestCheckUpdateAllowedReadsTheEnvironment|TestCLIResultStringMasksTokensAndLinkCodes|TestDefaultImageAndCLIFollowTheEnvironment|TestDeviationProblemsRefusesAnUnusedOrUndescribedDeviation|TestDoChunkedExpectingEarlyRefusalSendsNoContentLength|TestDoExpectingEarlyRefusalReturnsTheAnswerWhateverHappenedToTheWrite|TestEditionFollowsTheEnvironment|TestErrorNamesSchemaAndPath|TestEveryContractHasASchema|TestEveryDeviationHasADescriptionAndIsUsedByAScenario|TestFinishSavesTheLogOnlyForAFailedTest|TestFixedInEnvFollowsTheEnvironment|TestSummariesRequireTheirTwoTwoFields|TestTheDeclaredEditionMustBeTheOneTheImageStartsAs|TestTheTwoThreeContractsRequireTheirFields|TestFixedFollowsTheEnvironment|TestListSuffixAndUnknownName|TestLogFileName|TestLoopbackHostResolution|TestOneOffCLIContainerNeverPutsAValueOnTheCommandLine|TestOtherFormatsAreAsserted|TestParseAppEnv|TestParseFixed|TestPortTakenRecognisesDockersMessages|TestPublicHostAndExtraHostsReachTheContainerArguments|TestRedactTruncates|TestReferenceImageFollowsItsVariable|TestResponseDecode|TestSaveLogDoesNothingWithoutADirectory|TestSchemaRejectsExtraAndMissingFields|TestScrubRemovesCredentialShapes|TestScrubRemovesTheContentOfSecretFiles|TestSecretValuesListTheBareDatabasePasswordToo|TestServerViewWithSecretFieldIsRejected|TestTheReferenceIsPinnedByDigestTheSameEverywhere|TestUpdateRefusesNonReferenceImage|TestURLFormatsAreAsserted|TestWriteLogScrubsAndCreatesTheDirectory)$$' ./compat/harness/
	# The fake upstream's protocol eras (compat/fakes; local listeners only).
	go test -tags compat -count=1 -run '^(TestUpstreamDualEraAnswersDiscoverAndInitialize|TestUpstreamModernOnlyRefusesInitialize|TestUpstreamLegacyOnlyRefusesTheModernEra|TestUpstreamSetRawResultAnswersByteForByte|TestUpstreamAnnouncesListChangedOnlyWhenAsked|TestUpstreamServesChangeStreams|TestUpstreamScriptResultsAnswersInOrderAndRecordsParams|TestUpstreamSetMethodResultAnswersTaskRequests)$$' ./compat/fakes/
	# The smoke tools of scripts/smoke.sh, the egress trap and the self-check proxy (compat/cmd): every test there is Docker-free.
	go test -tags compat -count=1 ./compat/cmd/...
	go test -tags compat -count=1 -run '^(TestAuditPagingProblem|TestBothImagesAreTestedBeforePublishing|TestCopiesWholeContextSeesOnlyTheContextAsASource|TestCreateServerSyncFailureProblem|TestEveryLegScansTheImage|TestEveryWorkflowActionIsPinnedBySHA|TestGitHubReleaseOnlyWritesContents|TestHelmChartGuardRefusesBrokenCopies|TestMCPReaderIsLenient|TestOnlyPublishMayMintAnOIDCToken|TestOnlyPublishPushesTheChart|TestOnlyTheHighestReleaseMovesTheTags|TestPinProblemsCatchesAQuickStartImageOfAnotherMajor|TestPinProblemsCatchesAStalePin|TestPublishSignsAndAttestsTheListDigest|TestReleaseManifestCheckExitCodes|TestReleaseNotesTakeTheChangelogSection|TestReleaseTagsMoveOnlyForward|TestReleaseVersionCheckFollowsTheChart|TestReleaseWorkflowGuardRefusesBrokenCopies|TestReleaseWorkflowKeepsThePublishingPrivilegeAndNativeBuilds|TestTheCLIBinariesAreAttested|TestTheChartFollowsVERSION|TestTheChartPassesSecretsOnlyAsFiles|TestTheChartProbesTheRightPaths|TestTheChartRequiresPublicURLAndExistingSecret|TestTheChartRollsOutWithoutDowntime|TestTheChartRunsReadOnlyAsUser1000|TestTheCoreImageHasNoEE|TestTheEEImageIsLabelledCommercial|TestTheImageIsLabelledWithTheMITLicence|TestTheInstallCommandsPinTheRelease|TestTheWorkflowsInstallThePinnedHelm|TestRetryAfterProblem|TestSearchReadyProblem|TestUpgradeSourceIsTheReference)$$' ./compat/
	go test ./...
	$(MAKE) go-test-int

# Integration tests live in internal/platform, internal/modules, cmd (the entry programs) and ee. -p 1: testcontainers derives its session from the
# parent test process, so parallel test binaries race to create the shared reaper and some fail.
# The reaper removes a session's containers 10 s after its last client left; compiling the next
# package's test binary on a cold cache can take longer, and that binary then meets containers
# being removed. A minute covers it.
go-test-int:
	TESTCONTAINERS_RYUK_RECONNECTION_TIMEOUT=60s go test -tags integration -count=1 -p 1 ./internal/platform/... ./internal/modules/... ./cmd/... ./ee/...

# Regenerates compat/schemas from the zod contracts; CI fails when the committed files are stale.
compat-schemas:
	node --experimental-strip-types packages/contracts/scripts/export-json-schema.mjs compat/schemas

# The reference implementation the suite compares with (vectors, rankings, the database hand-over,
# the upgrade source, the goldens, the self-check base): the published image 2.4.0, pinned by the
# digest of its multi-arch index (linux/amd64, linux/arm64). The harness's defaultReferenceImage
# (compat/harness/stack.go) and compat/selfcheck/Dockerfile hold the same value; a Docker-free test
# keeps the three equal. The suite with the reference as the image under test: make
# compat-reference-run. compat-reference pulls it anonymously and checks that the local image
# carries its digest.
REFERENCE_IMAGE := ghcr.io/ai-pipes/mcp-registry:2.4.0@sha256:ed63c544271d7d011774b141124025baf9a0913f04ec486d36451d23505b3c1d
REFERENCE_REPO := $(firstword $(subst :, ,$(REFERENCE_IMAGE)))
REFERENCE_DIGEST := $(lastword $(subst @, ,$(REFERENCE_IMAGE)))
REFERENCE_CLI := mcp-registry

compat-reference:
	docker pull -q $(REFERENCE_IMAGE)
	@docker image inspect -f '{{range .RepoDigests}}{{println .}}{{end}}' $(REFERENCE_IMAGE) | grep -qx '$(REFERENCE_REPO)@$(REFERENCE_DIGEST)' || \
		{ echo "compat-reference: the local image does not carry $(REFERENCE_REPO)@$(REFERENCE_DIGEST)"; exit 1; }

print-reference-image:
	@echo $(REFERENCE_IMAGE)

# The image built from this tree (the Dockerfile's default target, the image a release ships),
# tagged mcp-registry:compat: the default image under test of the suite and the browser flows
# (harness defaultImage). It is built natively for the host architecture; PLATFORM builds another one
# (emulated where needed): make compat-image PLATFORM=linux/amd64, tagged
# mcp-registry:compat-linux-amd64 so that the host image is not overwritten. The Dockerfile reads the
# version from the VERSION file itself (no build argument), as go-build does; the image must report it.
PLATFORM :=
IMAGE := mcp-registry:compat$(if $(PLATFORM),-$(subst /,-,$(PLATFORM)))
compat-image: check-version
	docker build $(if $(PLATFORM),--platform $(PLATFORM)) -t $(IMAGE) .
	@got="$$(docker run --rm $(if $(PLATFORM),--platform $(PLATFORM)) $(IMAGE) mcp-registry --version)"; \
	if [ "$$got" != "$(VERSION)" ]; then echo "compat-image: the image reports version '$$got', VERSION says '$(VERSION)'"; exit 1; fi

# The enterprise image (the Dockerfile's target runtime-ee, ghcr.io/ai-pipes/mcp-registry-ee in a
# release), tagged mcp-registry-ee:compat: make compat-ee runs the suite against it (CI job
# compat-ee), and make compat hands a database to it and back. Its CLI is `mcp-registry` too and it
# reports VERSION.
IMAGE_EE := mcp-registry-ee:compat$(if $(PLATFORM),-$(subst /,-,$(PLATFORM)))
compat-image-ee: check-version
	docker build $(if $(PLATFORM),--platform $(PLATFORM)) --target runtime-ee -t $(IMAGE_EE) .
	@got="$$(docker run --rm $(if $(PLATFORM),--platform $(PLATFORM)) $(IMAGE_EE) mcp-registry --version)"; \
	if [ "$$got" != "$(VERSION)" ]; then echo "compat-image-ee: the image reports version '$$got', VERSION says '$(VERSION)'"; exit 1; fi

# The image TestUpgradeKeepsEverything starts from: the reference (the last release), so the image
# under test takes over a database the release operators run created (every new migration is judged
# on it), and rotates its key. Give it on the make command line to start from another image; empty
# (make compat COMPAT_UPGRADE_FROM=) makes the scenario a restart test of the image under test.
COMPAT_UPGRADE_FROM := $(REFERENCE_IMAGE)
UPGRADE_FROM_CLI := $(REFERENCE_CLI)
# The packages compat and compat-reference-run test (the whole suite by default).
COMPAT_PKGS := ./compat/...

# The whole suite against the image built from this tree (make compat-image) with every decided
# deviation (COMPAT_FIXED unset means all) and the real upgrade from the reference. The reference
# (make compat-reference) must exist: some scenarios compare with it on the same machine, and the
# database hand-over and upgrade scenarios start from it.
# COMPAT_ARGS adds go test arguments, e.g. make compat COMPAT_ARGS='-run ^TestPlatform' (the -run
# patterns per area are in CONTRIBUTING.md). Nothing here sets COMPAT_REFERENCE: it matters only for
# -update, which the harness allows only for the reference (see compat-reference-run). -p 1 runs the
# test packages (compat, compat/harness, compat/fakes, compat/cmd) one after another: concurrent
# stacks on one machine stall the apps, and a stalled app turns into flaky timeouts.
# The core run also needs the enterprise image (make compat-image-ee; COMPAT_EE_IMAGE names another):
# TestPlatformEditionHandOver hands a database between the two editions.
compat:
	@docker image inspect $(REFERENCE_IMAGE) >/dev/null 2>&1 || { echo "compat: the reference image $(REFERENCE_IMAGE) is missing: run make compat-reference"; exit 1; }
	@[ -n "$$COMPAT_IMAGE" ] || docker image inspect mcp-registry:compat >/dev/null 2>&1 || { echo "compat: the image mcp-registry:compat is missing: run make compat-image"; exit 1; }
	@[ "$$COMPAT_EDITION" = ee ] || docker image inspect "$${COMPAT_EE_IMAGE:-mcp-registry-ee:compat}" >/dev/null 2>&1 || { echo "compat: the enterprise image $${COMPAT_EE_IMAGE:-mcp-registry-ee:compat} is missing: run make compat-image-ee"; exit 1; }
	@$(if $(COMPAT_UPGRADE_FROM),docker image inspect $(COMPAT_UPGRADE_FROM) >/dev/null 2>&1 || { echo "compat: the upgrade source $(COMPAT_UPGRADE_FROM) is missing: pull it or name another one"; exit 1; },true)
	$(if $(COMPAT_UPGRADE_FROM),COMPAT_UPGRADE_FROM='$(COMPAT_UPGRADE_FROM)' COMPAT_UPGRADE_FROM_CLI='$(UPGRADE_FROM_CLI)') \
		go test -tags compat -count=1 -p 1 -timeout 45m $(COMPAT_ARGS) $(COMPAT_PKGS)

# The same suite against the enterprise image built from this tree (make compat-image-ee), declared
# as such: COMPAT_EDITION=ee selects the enterprise branches of the few scenarios where the editions
# differ by design (its own migration set, no downgrade guard, the reference refusing its database,
# the licence warning), and the harness checks every start of the image under test against the
# edition its `starting` record names, so the enterprise image run without the declaration (or the
# core with it) fails at the first boot. CI job compat-ee.
compat-ee:
	@docker image inspect mcp-registry-ee:compat >/dev/null 2>&1 || { echo "compat-ee: the image mcp-registry-ee:compat is missing: run make compat-image-ee"; exit 1; }
	COMPAT_IMAGE=mcp-registry-ee:compat COMPAT_EDITION=ee $(MAKE) compat

# The reference leg: the same suite with the published 2.4.0 (REFERENCE_IMAGE) as the image under
# test, so every reference branch of a decided deviation (none while the registry is empty) stays
# asserted and the vector and ranking comparisons become determinism checks (the upgrade scenario a
# restart test). Everything the harness would otherwise default to the image built from this tree is
# set explicitly: the reference's CLI, no decided deviation (COMPAT_FIXED set and empty) and the
# upgrade source with its CLI. Goldens are rewritten only here
# (the harness refuses -update for any other image, and with a decided deviation selected):
#   make compat-reference-run COMPAT_REFERENCE=1 COMPAT_PKGS=./compat/ COMPAT_ARGS='-run ^TestCLIVersion$$ -update'
# (one package and the one scenario that owns the golden: -update is global, and only the packages
# that import the harness know the flag).
compat-reference-run:
	@docker image inspect $(REFERENCE_IMAGE) >/dev/null 2>&1 || { echo "compat-reference-run: the reference image $(REFERENCE_IMAGE) is missing: run make compat-reference"; exit 1; }
	@$(if $(COMPAT_UPGRADE_FROM),docker image inspect $(COMPAT_UPGRADE_FROM) >/dev/null 2>&1 || { echo "compat-reference-run: the upgrade source $(COMPAT_UPGRADE_FROM) is missing: pull it or name another one"; exit 1; },true)
	COMPAT_IMAGE='$(REFERENCE_IMAGE)' COMPAT_CLI='$(REFERENCE_CLI)' COMPAT_FIXED= COMPAT_EDITION= \
		$(if $(COMPAT_UPGRADE_FROM),COMPAT_UPGRADE_FROM='$(COMPAT_UPGRADE_FROM)' COMPAT_UPGRADE_FROM_CLI='$(UPGRADE_FROM_CLI)') \
		$(if $(COMPAT_REFERENCE),COMPAT_REFERENCE='$(COMPAT_REFERENCE)') \
		go test -tags compat -count=1 -p 1 -timeout 45m $(COMPAT_ARGS) $(COMPAT_PKGS)

# The browser flows (e2e/flows, Playwright with Chromium) against the image COMPAT_IMAGE (default
# mcp-registry:compat, see compat-image, with every decided deviation), orchestrated from Go. Needs
# `pnpm install` and `pnpm exec playwright install chromium`. Not part of `make compat` (tag e2e).
# It also runs the control API's own tests (TestControl*); the Docker-free ones (TestControlRefuses*,
# TestControlEcho*: the guarantee behind the API's token and fixed operations; TestPlaywrightArgs*:
# the arguments refused) run in go-verify too. Traces of a failed run:
# node_modules/.cache/playwright/flows-results (or E2E_OUTPUT_DIR). E2E_PLAYWRIGHT_ARGS='03-tokens.spec.ts'
# runs one spec file (space-separated arguments only: a test title with spaces cannot be passed,
# pass its file; --list and --pass-with-no-tests are refused, as are --retries, --grep-invert,
# --shard, --last-failed, --only-changed, -c and --config in any form).
e2e-flows:
	@[ -n "$$COMPAT_IMAGE" ] || docker image inspect mcp-registry:compat >/dev/null 2>&1 || { echo "e2e-flows: the image mcp-registry:compat is missing: run make compat-image"; exit 1; }
	go test -tags "compat e2e" -count=1 -timeout 30m -v -run '^(TestBrowserFlows|TestControl)' ./compat/e2e/

# The load comparison (compat/load_test.go, build tags compat and load, so neither make compat nor
# go-verify runs it): the same fixtures and traffic against two images, one stack at a time, a
# Markdown table on stdout and in LOAD_OUT (default a file under the system temp dir). It reports
# and asserts nothing. A is the reference (REFERENCE_IMAGE, make compat-reference), B the
# image built from this tree (make compat-image); every variable can be given on the make command line:
#   make load-compare LOAD_IMAGE_B=mcp-registry:other LOAD_OUT=/tmp/load.md
# LOAD_FIXED_A/B are the COMPAT_FIXED the harness boots A and B with (it only selects the branch a
# scenario asserts; the load test asserts none). About 3 minutes.
LOAD_IMAGE_A := $(REFERENCE_IMAGE)
LOAD_CLI_A := $(REFERENCE_CLI)
LOAD_IMAGE_B := mcp-registry:compat
LOAD_CLI_B := mcp-registry
LOAD_FIXED_A :=
LOAD_FIXED_B := all
LOAD_OUT :=
load-compare:
	@docker image inspect '$(LOAD_IMAGE_A)' >/dev/null 2>&1 || { echo "load-compare: the image A '$(LOAD_IMAGE_A)' is missing: run make compat-reference (or give LOAD_IMAGE_A)"; exit 1; }
	@docker image inspect '$(LOAD_IMAGE_B)' >/dev/null 2>&1 || { echo "load-compare: the image B '$(LOAD_IMAGE_B)' is missing: run make compat-image (or give LOAD_IMAGE_B)"; exit 1; }
	LOAD_IMAGE_A='$(LOAD_IMAGE_A)' LOAD_CLI_A='$(LOAD_CLI_A)' LOAD_FIXED_A='$(LOAD_FIXED_A)' \
		LOAD_IMAGE_B='$(LOAD_IMAGE_B)' LOAD_CLI_B='$(LOAD_CLI_B)' LOAD_FIXED_B='$(LOAD_FIXED_B)' \
		$(if $(LOAD_OUT),LOAD_OUT='$(LOAD_OUT)') \
		go test -tags "compat load" -count=1 -timeout 30m -run '^TestLoadCompare$$' -v ./compat/

# Proves the suite can fail: runs named scenarios against the reference image (the published 2.4.0,
# REFERENCE_IMAGE) behind a distorting proxy (compat/selfcheck, the Go proxy compat/cmd/selfcheck-proxy). The base is SELFCHECK_BASE when the
# caller sets it (environment or make command line), else harness.ReferenceImage (COMPAT_REFERENCE_IMAGE,
# else the published reference); the published reference is pulled either way. Slow; CI runs it
# daily (compat-selfcheck.yml), not on pull requests.
compat-selfcheck: compat-reference
	go test -tags "compat selfcheck" -count=1 -timeout 90m -v ./compat/selfcheck/

# The Helm chart (deploy/helm/mcp-registry). helm-lint: helm lint --strict and the values schema's
# refusals, with the helm that scripts/helm-smoke.sh pins (downloaded into a temporary directory,
# SHA-256 checked; only curl needed). helm-smoke: the chart in a throwaway kind cluster against the
# image HELM_SMOKE_IMAGE (default mcp-registry:compat, make compat-image): probes, CLI, /mcp, a
# rolling upgrade without a failed /readyz. The Docker-free checks of the chart's files run in
# go-verify (compat/helm_chart_test.go).
helm-lint:
	bash scripts/helm-smoke.sh --lint

helm-smoke:
	bash scripts/helm-smoke.sh

go-build: check-version
	go build -ldflags "-X main.version=$(VERSION)" -o bin/mcp-registry ./cmd/mcp-registry

# The client CLI (cmd/skills-registry): a static binary for the host, bin/skills-registry, which
# reports VERSION (skills-registry --version).
go-build-cli: check-version
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/skills-registry ./cmd/skills-registry

# The client CLI's release assets in dist/cli/ (scripts/cli-dist.sh): a static binary per platform
# (skills-registry-<os>-<arch>[.exe] for linux, darwin and windows on amd64 and arm64), NOTICES (a
# copy of third_party/cli/NOTICES) and SHA256SUMS. The release workflow's cli job attaches them to
# the GitHub Release.
cli-dist: check-version
	rm -rf dist/cli
	bash scripts/cli-dist.sh

# The enterprise edition's binary (cmd/mcp-registry-ee: the core with ee/), without the local
# embedder like go-build. Not shipped as an image yet.
go-build-ee: check-version
	go build -ldflags "-X main.version=$(VERSION)" -o bin/mcp-registry-ee ./cmd/mcp-registry-ee

# --- The code runner (ee/code-runner, Enterprise Edition) -------------------------------------------
#
# Its image, mcp-registry-code-runner, is built from DOCKERFILE (ee/code-runner/Dockerfile.rust, the
# Rust runner) with the repository root as the context, tagged mcp-registry-code-runner:dev, then
# checked: it runs as 1000:1000; its files hold no package manager and no shell (docker export of a
# created container); its binaries were built without feature probes (neither holds --probe,
# CODE_RUNNER_TEST_ or bench-run); its runner carries the issuer's licence keys (`code-runner
# licence-keys` prints what it builds in, byte for byte as include_str! embeds the file:
# ee/code-runner/licence-keys.json; only the test target has the test pair); and it answers /healthz
# with a read-only root, no capabilities and another user, through a port published on the host's
# loopback (curl on the host).
CODE_RUNNER_IMAGE := mcp-registry-code-runner:dev
DOCKERFILE ?= ee/code-runner/Dockerfile.rust
CODE_RUNNER_MONTY := $(shell sed -n 's/^pub const ENGINE_VERSION: &str = "\(.*\)";$$/\1/p' ee/code-runner/crates/protocol/src/lib.rs)
code-runner-image:
	docker build -f $(DOCKERFILE) -t $(CODE_RUNNER_IMAGE) .
	@user="$$(docker image inspect -f '{{.Config.User}}' $(CODE_RUNNER_IMAGE))"; \
	if [ "$$user" != 1000:1000 ]; then echo "code-runner-image: the image runs as '$$user', not 1000:1000"; exit 1; fi
	@id="$$(docker create $(CODE_RUNNER_IMAGE))" || { echo "code-runner-image: cannot create a container of the image"; exit 1; }; \
	files="$$(docker export "$$id" | tar -t)"; status=$$?; \
	probes="$$({ docker cp "$$id":/app - || echo code-runner-image-cp-failed; } \
		| grep -aoE -- '--probe|CODE_RUNNER_TEST_|bench-run|code-runner-image-cp-failed' | sort -u)"; \
	docker rm "$$id" >/dev/null; \
	if [ $$status -ne 0 ] || [ -z "$$files" ]; then echo "code-runner-image: cannot list the image's files"; exit 1; fi; \
	if echo "$$files" | grep -Eq '(^|/)(apt|apt-get|apt-cache|apt-config|apt-mark|dpkg|dpkg-deb|dpkg-query|sh|bash|dash|ash|busybox|node|npm|npx|corepack|yarn|yarnpkg|pnpm)$$'; then \
		echo "code-runner-image: the image holds a package manager or a shell"; exit 1; fi; \
	case "$$probes" in *code-runner-image-cp-failed*) echo "code-runner-image: cannot copy /app out of the image"; exit 1 ;; esac; \
	if [ -n "$$probes" ]; then echo "code-runner-image: its binaries were built with feature probes"; exit 1; fi
	@docker run --rm $(CODE_RUNNER_IMAGE) licence-keys | cmp -s - ee/code-runner/licence-keys.json \
		|| { echo "code-runner-image: its licence keys are not ee/code-runner/licence-keys.json"; exit 1; }
	@id="$$(docker run -d --rm --read-only --cap-drop ALL --security-opt no-new-privileges --user 65534 \
		-p 127.0.0.1::8080 -e CODE_RUNNER_TOKEN="$$(openssl rand -hex 32)" $(CODE_RUNNER_IMAGE))"; \
	if [ -z "$$id" ]; then echo "code-runner-image: the container did not start"; exit 1; fi; \
	trap 'docker stop -t 1 '"$$id"' >/dev/null' EXIT; \
	addr="$$(docker port "$$id" 8080/tcp | head -n 1)"; \
	want='{"protocol":1,"engine":"monty","engineVersion":"$(CODE_RUNNER_MONTY)"}'; \
	for i in 1 2 3 4 5 6 7 8 9 10; do \
		got="$$(curl -fsS --max-time 2 "http://$$addr/healthz" 2>/dev/null)" && [ -n "$$got" ] && break; \
		sleep 1; \
	done; \
	if [ "$$got" != "$$want" ]; then echo "code-runner-image: /healthz answers '$$got', want '$$want'"; exit 1; fi; \
	echo "code-runner-image: $(CODE_RUNNER_IMAGE) checked"

# Its third-party notices, ee/code-runner/third_party/cargo/NOTICES (tools/notices; the image ships
# them): the crates compiled into its two binaries for linux/amd64 and linux/arm64, from
# ee/code-runner/Cargo.lock. Needs cargo (it fetches the crate sources its cache lacks).
code-runner-notices:
	go run ./tools/notices code-runner

# --- The local embedder (build tag onnx) ---------------------------------------------------------
#
# The package internal/modules/search/infra/onnx compiles its cgo files only with `-tags onnx`;
# `make go-verify` never needs native libraries. Local builds and tests of the tagged code use the
# libraries below, downloaded into a git-ignored cache (.cache/native/<platform>/) with every
# SHA-256 verified and nothing downloaded ever executed (native/fetch.sh).
#
# Pins: URLs and SHA-256 values live only in internal/modules/search/infra/onnx/native/pins.env
# (provenance in its header). The Makefile includes it for the file name; fetch.sh and the
# Dockerfile stage go-native read it themselves, so there is one list. A Go test fails if a
# pin is repeated elsewhere.
include internal/modules/search/infra/onnx/native/pins.env
NATIVE_ROOT := .cache/native
NATIVE_PLATFORM := $(shell go env GOOS)-$(shell go env GOARCH)
NATIVE_KEY := $(subst -,_,$(NATIVE_PLATFORM))
NATIVE_DIR := $(NATIVE_ROOT)/$(NATIVE_PLATFORM)
NATIVE_ABS := $(abspath $(NATIVE_DIR))

ONNX_PKG := ./internal/modules/search/infra/onnx/...
# Variables the tagged tests read (names are for local development only, not operator settings).
ONNX_TEST_ENV = CGO_ENABLED=1 CGO_LDFLAGS="-L$(NATIVE_ABS)" ONNX_TEST_LIB="$(NATIVE_ABS)/$(ORT_FILE_$(NATIVE_KEY))" ONNX_TEST_MODEL_DIR="$(abspath $(NATIVE_ROOT))/models"

native-libs:
	@test -n "$(ORT_FILE_$(NATIVE_KEY))" || { echo "native-libs: no pinned libraries for $(NATIVE_PLATFORM)"; exit 1; }
	sh internal/modules/search/infra/onnx/native/fetch.sh $(NATIVE_PLATFORM) $(NATIVE_DIR)

# The model and tokenizer both servers use (revision and SHA-256 pinned in pins.env), in the layout
# <root>/<MODEL_NAME>/, fetched by fetch-model.sh (curl and sha256sum, no Node; nothing downloaded
# is executed). The Dockerfile stage model runs the same script.
native-model:
	sh internal/modules/search/infra/onnx/native/fetch-model.sh $(NATIVE_ROOT)/models

go-vet-onnx: native-libs
	$(ONNX_TEST_ENV) go vet -tags onnx $(ONNX_PKG)

go-lint-onnx: native-libs
	$(ONNX_TEST_ENV) go run $(GOLANGCI_LINT) run --build-tags onnx $(ONNX_PKG)

go-test-onnx: native-libs native-model
	$(ONNX_TEST_ENV) go test -tags onnx -count=1 $(ONNX_PKG)

go-verify-onnx: go-vet-onnx go-lint-onnx go-test-onnx

# The licence issuer's public keys and grace period the Rust code runner builds in
# (ee/code-runner/licence-keys.json), and the test pair's for its test build (licence-keys.test.json,
# cargo feature test-keys), both from ee/platform/license; TestRunnerKeysMatch and TestKeysgen keep
# the committed files equal to it (as JSON). The files are laid out by the repository's formatter, as the
# pre-commit hook would.
code-runner-keys:
	go run ./ee/platform/license/cmd/keysgen > ee/code-runner/licence-keys.json
	go run ./ee/platform/license/cmd/keysgen -test > ee/code-runner/licence-keys.test.json
	pnpm vp check --fix ee/code-runner/licence-keys.json ee/code-runner/licence-keys.test.json

# The Rust workspace of the code runner (ee/code-runner, crates/): format, clippy, tests and the
# dependency policy (deny.toml). The toolchain comes from ee/code-runner/rust-toolchain.toml. The
# service is linted and tested a second time built with the test pair's keys (feature test-keys),
# for its process tests that start runs. The tests run with feature probes (the sandbox's probes
# and their CODE_RUNNER_TEST_* variables, `code-runner bench-run`), which no published build has;
# the workspace is linted with and without it.
CODE_RUNNER_TEST_KEYS := -p code-runner --all-targets --locked --features test-keys
CODE_RUNNER_PROBES := --features code-runner-run/probes,code-runner/probes
code-runner-verify:
	@command -v cargo >/dev/null && command -v cargo-deny >/dev/null \
		|| { echo "code-runner-verify: install rustup and cargo-deny (see ee/code-runner/README.md)"; exit 1; }
	cd ee/code-runner && cargo fmt --check && cargo clippy --workspace --all-targets --locked -- -D warnings \
		&& cargo clippy --workspace --all-targets --locked $(CODE_RUNNER_PROBES) -- -D warnings \
		&& cargo clippy $(CODE_RUNNER_TEST_KEYS) -- -D warnings \
		&& cargo test --workspace --locked $(CODE_RUNNER_PROBES) && cargo test $(CODE_RUNNER_TEST_KEYS) \
		&& cargo deny check

# The same tests in a Linux container, for the Linux-only ones (the sandbox) on macOS. The image
# carries the toolchain version of rust-toolchain.toml, pinned by digest; the cargo caches (the registry
# and the git checkouts, Monty's among them) are volumes. Two build jobs keep Docker Desktop's memory.
CODE_RUNNER_RUST_IMAGE := rust:1.100.1-slim-bookworm@sha256:47145dcd375f5f2a29b245a79009b5a341c6001cf42e9bff5f5e5ab9f4abf16a
code-runner-test-linux:
	docker run --rm -v "$(CURDIR)/ee:/work/ee" -w /work/ee/code-runner \
		-v mcp-registry-code-runner-cargo:/usr/local/cargo/registry \
		-v mcp-registry-code-runner-git:/usr/local/cargo/git \
		-v mcp-registry-code-runner-target:/work/ee/code-runner/target \
		-e CARGO_BUILD_JOBS=2 \
		$(CODE_RUNNER_RUST_IMAGE) sh -c 'cargo test --workspace --locked $(CODE_RUNNER_PROBES) && cargo test $(CODE_RUNNER_TEST_KEYS)'

# The system calls a run process makes once it has closed itself, for its seccomp allow-list
# (ee/code-runner/crates/run/src/sandbox/syscalls_*.rs): the engine's test corpus runs through
# code-runner-run under strace (tests/sandbox_corpus.rs, CODE_RUNNER_SYSCALLS_TRACE) with the filter
# left off, and every call after the point where the filter goes on is counted, with the file
# descriptors of read and write and any executable mapping. CODE_RUNNER_ARCH is arm64 or amd64
# (emulated on a host of the other kind); each has its own target volume (CODE_RUNNER_SYSCALLS_VOLUME
# may name code-runner-test-linux's to reuse its build on a host of that architecture). strace needs
# ptrace: this container, and no other, runs with SYS_PTRACE and without Docker's seccomp profile.
CODE_RUNNER_ARCH ?= arm64
CODE_RUNNER_SYSCALLS_VOLUME ?= mcp-registry-code-runner-target-$(CODE_RUNNER_ARCH)
code-runner-syscalls:
	docker run --rm --platform linux/$(CODE_RUNNER_ARCH) --cap-add SYS_PTRACE --security-opt seccomp=unconfined \
		-v "$(CURDIR)/ee:/work/ee" -w /work/ee/code-runner \
		-v mcp-registry-code-runner-cargo:/usr/local/cargo/registry \
		-v mcp-registry-code-runner-git:/usr/local/cargo/git \
		-v $(CODE_RUNNER_SYSCALLS_VOLUME):/work/ee/code-runner/target \
		-e CARGO_BUILD_JOBS=2 \
		$(CODE_RUNNER_RUST_IMAGE) sh -c '\
			apt-get update -qq && apt-get install -y -qq --no-install-recommends strace >/dev/null \
			&& rm -rf /tmp/trace && mkdir /tmp/trace \
			&& { CODE_RUNNER_SYSCALLS_TRACE=/tmp/trace cargo test --locked -p code-runner-run --features probes \
				--test sandbox_corpus -- --test-threads 1 \
				|| echo "(tests failed under strace, which slows them past some time bounds)"; } \
			&& cd /tmp/trace && n=$$(ls | wc -l) && echo "runs traced: $$n" && test $$n -gt 0 \
			&& for f in run-*; do sed -n "/getppid(/,\$$p" $$f | sed 1d | grep -v "<\.\.\. getppid resumed>"; done > after \
			&& echo "system calls after the filter point ($$(uname -m)):" \
			&& sed -E "s/^[0-9]+ +//; s/^<\.\.\. ([a-z0-9_]+) resumed>/\1(/" after \
				| grep -oE "^[a-z0-9_]+\(" | tr -d "(" | sort | uniq -c | sort -rn \
			&& echo "read and write, by file descriptor:" \
			&& sed -E "s/^[0-9]+ +//" after | grep -oE "^(read|write)\([0-9]+" | sort | uniq -c \
			&& echo "executable mappings: $$(grep -cE "(mmap|mprotect)\(.*PROT_EXEC" after)"'

# The conformance suite against a runner image: the protocol of the design seen from outside, run on
# the images built from DOCKERFILE (its targets test and runtime; the TypeScript runner's
# ee/code-runner/Dockerfile has the same). CODE_RUNNER_INT_BUILD_ARGS and CODE_RUNNER_INT_PREBUILT=1
# are read by the tests (fixture_int_test.go).
code-runner-conformance:
	CODE_RUNNER_INT_DOCKERFILE=$(DOCKERFILE) go test -tags integration -count=1 -run 'TestConformance|TestContainer|TestFresh|TestStarts|TestScaling' ./ee/modules/codemode/infra/runner/
