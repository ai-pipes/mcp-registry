//go:build compat

package compat_test

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// The release workflow is the only place in the repository with packages: write. These pins keep
// its shape (Docker-free, run by make go-verify):
//   - the workflow grants contents: read and nothing else; its triggers are exactly push (only
//     tags: ['v*']), workflow_dispatch and pull_request (no pull_request_target, workflow_call,
//     workflow_run, schedule or anything else that could run it with other privileges or inputs);
//   - only the publishing jobs (push-digest, publish, attest-cli, github-release) have a write
//     permission: packages: write for push-digest and publish, id-token: write and attestations:
//     write (the OIDC token Sigstore certifies, the attestations GitHub stores) for publish and
//     attest-cli alone, and contents: write (the GitHub Release) for github-release alone, which
//     needs publish, cli and attest-cli and builds, pushes and signs nothing; each of them runs only
//     if the event is a push of a tag and needs the test job; every other job has no permissions key
//     or contents: read (scopes set to none allowed);
//   - the cli job builds the client CLI's release assets on every event (no if) with no write
//     permission: it runs make cli-dist (six static binaries, SHA256SUMS, NOTICES), checks the
//     linux/amd64 binary's --version against VERSION and that both linux binaries are statically
//     linked, and uploads dist/cli/ as the workflow artifact cli; attest-cli downloads it, checks
//     SHA256SUMS, attests the build provenance of the binaries and SHA256SUMS and verifies each
//     attestation; github-release downloads it and attaches it to the Release with gh release upload;
//   - the tagged commit must be on main or on release/<major>.x of the tag's major (the test job's
//     ancestry check); publish publishes the exact version tag always and the moving tags (X.Y, X,
//     latest) only as scripts/release-tags.mjs decides from every v* tag (metadata-action's own
//     latest is switched off), so a maintenance release never takes latest from a newer major;
//   - publish signs (cosign, keyless), attests the build provenance and attests an SPDX SBOM of the
//     one list digest its tag check recorded, after that check, and verifies them; nothing outside
//     the publishing jobs signs or attests, and an SBOM action there gets no token;
//   - only publish pushes the Helm chart: after the image is signed and verified it installs the
//     pinned helm, packages deploy/helm/mcp-registry at the VERSION file's version, pushes it to
//     oci://<registry>/<owner>/charts, signs the digest the push reported and verifies that
//     signature; no other job pushes a chart or logs in to a chart registry, and the rehearsal's
//     assembly lints and packages the chart the same way (its helm installer gets no token);
//   - every leg of the test job scans its candidate with Grype and fails on a critical
//     vulnerability with a fix available, before it records what it tested;
//   - every action of every workflow is pinned by a full commit SHA with its version in a comment;
//   - nothing outside the publishing jobs (workflow-level env, defaults and the rest, every other
//     job with its env, defaults and steps) mentions a secret or the workflow token, or pushes an
//     image;
//   - no emulation: no QEMU or binfmt, no --platform in a command, and every image build names its
//     platform through the matrix of a job that pairs linux/amd64 with ubuntu-latest and linux/arm64
//     with ubuntu-24.04-arm (each architecture built and run on its own runner);
//   - the pushed image is labelled org.opencontainers.image.licenses with its leg's licence (MIT for
//     the core, LicenseRef-mcp-registry-ee AND MIT for -ee): the push-digest job's metadata-action
//     step sets it explicitly (otherwise it takes GitHub's licence detection, which overrides the
//     Dockerfile's LABEL) and its image build takes that step's labels;
//   - both images (core: target runtime, ee: target runtime-ee, ghcr.io/<owner>/<repo>-ee) are built,
//     tested (version, scan, edition, both smokes) on both platforms and published by the same
//     steps; the chart is pushed on the core's leg only; the core image reads no enterprise stage
//     and no ee/ file.

const releaseWorkflowPath = "../.github/workflows/release.yml"

// publishingJobs are the only jobs that may hold a write permission or read the workflow token.
var publishingJobs = []string{"push-digest", "publish", "attest-cli", "github-release"}

// writeScopes are the write permissions each publishing job may hold: both push, only publish signs
// and attests (id-token mints the OIDC token Sigstore certifies, attestations stores them at GitHub).
var writeScopes = map[string][]string{
	"push-digest": {"packages"},
	"publish":     {"attestations", "id-token", "packages"},
	// attest-cli attests the client CLI's binaries (GitHub attestations, no registry).
	"attest-cli": {"attestations", "id-token"},
	// github-release writes the tag's GitHub Release, and nothing else.
	"github-release": {"contents"},
}

// nativeRunners pairs each platform with the GitHub-hosted runner of that architecture.
var nativeRunners = map[string]string{"linux/amd64": "ubuntu-latest", "linux/arm64": "ubuntu-24.04-arm"}

// tagPushCondition is the exact `if:` of every job that holds packages: write: a push event that
// is a tag (the push trigger lists only v* tags; the second half keeps it so if a branch is added).
const tagPushCondition = "github.event_name == 'push' && github.ref_type == 'tag'"

// allowedTriggers are the workflow's triggers: a tag push releases, the other two rehearse.
var allowedTriggers = []string{"pull_request", "push", "workflow_dispatch"}

// secretMentions are the texts that read a secret or the workflow token.
var secretMentions = []string{"secrets.", "github.token", "GITHUB_TOKEN"}

func releaseWorkflowProblems(raw []byte) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	var wf map[string]any
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		return []string{"release.yml does not parse: " + err.Error()}
	}
	text := string(raw)
	for _, banned := range []string{"setup-qemu-action", "binfmt"} {
		if strings.Contains(text, banned) {
			add("release.yml mentions %s: build each architecture on its own runner, never emulated", banned)
		}
	}

	if perms, ok := wf["permissions"].(map[string]any); !ok || len(perms) != 1 || perms["contents"] != "read" {
		add("the workflow permissions are %v, want exactly contents: read", wf["permissions"])
	}
	on, _ := wf["on"].(map[string]any)
	if len(on) == 0 {
		add("on is %v, want the triggers %v as a map", wf["on"], allowedTriggers)
	}
	for _, trigger := range sortedKeys(on) {
		if !slices.Contains(allowedTriggers, trigger) {
			add("trigger %s is not allowed: the triggers are exactly %v (another trigger could run the workflow with other privileges, secrets or inputs)", trigger, allowedTriggers)
		}
	}
	for _, trigger := range allowedTriggers {
		if _, ok := on[trigger]; !ok {
			add("trigger %s is missing: the triggers are exactly %v", trigger, allowedTriggers)
		}
	}
	push, _ := on["push"].(map[string]any)
	tags, _ := push["tags"].([]any)
	if len(push) != 1 || len(tags) != 1 || tags[0] != "v*" {
		add("on.push is %v, want only tags: ['v*'] (a push event must mean a release tag)", on["push"])
	}

	// Everything at the workflow level (env, defaults, concurrency, run-name...) reaches every job.
	for _, key := range sortedKeys(wf) {
		if key == "jobs" {
			continue
		}
		section, _ := yaml.Marshal(wf[key])
		for _, token := range secretMentions {
			if strings.Contains(string(section), token) {
				add("the workflow's %s mentions %s: it reaches every job, and only %v may read a secret or the workflow token", key, token, publishingJobs)
			}
		}
	}

	jobs, _ := wf["jobs"].(map[string]any)
	if len(jobs) == 0 {
		add("release.yml has no jobs")
	}
	for _, name := range sortedKeys(jobs) {
		job, _ := jobs[name].(map[string]any)
		publishing := slices.Contains(publishingJobs, name)
		jobText, _ := yaml.Marshal(job)

		switch perms := job["permissions"].(type) {
		case nil:
		case map[string]any:
			for _, scope := range sortedKeys(perms) {
				value := perms[scope]
				switch {
				case value == "none", scope == "contents" && value == "read":
				case !publishing:
					add("job %s has permission %s: %v; a job other than %v gets at most contents: read", name, scope, value, publishingJobs)
				case value == "read":
				case value != "write" || !slices.Contains(writeScopes[name], scope):
					add("job %s has permission %s: %v; its write permissions are at most %v", name, scope, value, writeScopes[name])
				}
			}
		default:
			add("job %s sets permissions to %v; name each scope", name, perms)
		}

		if publishing {
			if job["if"] != tagPushCondition {
				add("job %s runs if %q, want exactly %q (a push of a tag)", name, job["if"], tagPushCondition)
			}
			if !slices.Contains(stringList(job["needs"]), "test") {
				add("job %s needs %v, want the test job among them", name, job["needs"])
			}
		} else {
			for _, token := range secretMentions {
				if strings.Contains(string(jobText), token) {
					add("job %s mentions %s: only %v may read a secret or the workflow token", name, token, publishingJobs)
				}
			}
		}

		steps, _ := job["steps"].([]any)
		for i, s := range steps {
			step, _ := s.(map[string]any)
			label := fmt.Sprintf("job %s step %d", name, i+1)
			if n, ok := step["name"].(string); ok {
				label = fmt.Sprintf("job %s step %q", name, n)
			}
			run, _ := step["run"].(string)
			if strings.Contains(run, "--platform") {
				add("%s runs a command with --platform: no emulated build or run", label)
			}
			if !publishing && (strings.Contains(run, "docker push") || (strings.Contains(run, "imagetools create") && !strings.Contains(run, "--dry-run"))) {
				add("%s pushes to a registry: only %v may", label, publishingJobs)
			}
			uses, _ := step["uses"].(string)
			if !publishing {
				problems = append(problems, rehearsalStepProblems(label, run, uses, step)...)
			}
			if !strings.HasPrefix(uses, "docker/build-push-action@") {
				continue
			}
			with, _ := step["with"].(map[string]any)
			if with["platforms"] != "${{ matrix.platform }}" {
				add("%s builds for platforms %v, want ${{ matrix.platform }} (one native platform per runner)", label, with["platforms"])
			}
			outputs, _ := with["outputs"].(string)
			if !publishing && (with["push"] != false || strings.Contains(outputs, "push=true")) {
				add("%s may push (push: %v, outputs: %q): only %v may; set push: false", label, with["push"], outputs, publishingJobs)
			}
			for _, p := range nativeMatrixProblems(job) {
				add("%s: %s", label, p)
			}
		}
	}
	if digestJob, ok := jobs["push-digest"].(map[string]any); ok {
		problems = append(problems, licenceLabelProblems(digestJob)...)
	} else {
		add("release.yml has no push-digest job")
	}
	problems = append(problems, bothImagesProblems(jobs)...)
	problems = append(problems, oidcProblems(jobs)...)
	problems = append(problems, signingProblems(jobs)...)
	problems = append(problems, scanProblems(jobs)...)
	problems = append(problems, chartProblems(jobs)...)
	problems = append(problems, cliProblems(jobs)...)
	problems = append(problems, cliAttestProblems(jobs)...)
	problems = append(problems, githubReleaseProblems(jobs)...)
	problems = append(problems, ancestryProblems(jobs)...)
	problems = append(problems, movingTagProblems(jobs)...)
	problems = append(problems, pinnedActionProblems(text)...)
	return slices.Compact(problems)
}

// signingJob is the one job that signs and attests the images.
const signingJob = "publish"

// oidcJobs are the only jobs that may mint an OIDC token or write an attestation: publish (the
// images) and cliAttestJob (the client CLI's binaries).
var oidcJobs = []string{signingJob, cliAttestJob}

// oidcProblems: id-token and attestations are held by oidcJobs alone, as write.
func oidcProblems(jobs map[string]any) []string {
	var problems []string
	for _, name := range sortedKeys(jobs) {
		job, _ := jobs[name].(map[string]any)
		perms, _ := job["permissions"].(map[string]any)
		attester := slices.Contains(oidcJobs, name)
		for _, scope := range []string{"id-token", "attestations"} {
			value, held := perms[scope]
			switch {
			case attester && value != "write":
				problems = append(problems, fmt.Sprintf("job %s has %s: %v, want write (it signs and attests)", name, scope, value))
			case !attester && held && value != "none":
				problems = append(problems, fmt.Sprintf("job %s has %s: %v; only %v may mint an OIDC token or write an attestation", name, scope, value, oidcJobs))
			}
		}
	}
	for _, name := range oidcJobs {
		if _, ok := jobs[name]; !ok {
			problems = append(problems, "release.yml has no "+name+" job")
		}
	}
	return problems
}

// rehearsalStepProblems judges a step of a job that is not a publishing job (it runs in every
// rehearsal): it signs and attests nothing, and an SBOM action gets no token (the action defaults
// its github-token input to the workflow token, which it needs only to upload).
func rehearsalStepProblems(label, run, uses string, step map[string]any) []string {
	var problems []string
	for _, cmd := range []string{"cosign sign", "cosign attest"} {
		if strings.Contains(run, cmd) {
			problems = append(problems, fmt.Sprintf("%s runs %s: only %s signs or attests", label, cmd, signingJob))
		}
	}
	if strings.HasPrefix(uses, "actions/attest") {
		problems = append(problems, fmt.Sprintf("%s uses %s: only %s attests", label, uses, signingJob))
	}
	if strings.HasPrefix(uses, "azure/setup-helm@") {
		with, _ := step["with"].(map[string]any)
		if token, ok := with["token"]; !ok || token != "" {
			problems = append(problems, fmt.Sprintf("%s hands the helm installer a token (token: %v); set token: '' outside the publishing jobs", label, with["token"]))
		}
	}
	if strings.HasPrefix(uses, "anchore/sbom-action@") {
		with, _ := step["with"].(map[string]any)
		if token, ok := with["github-token"]; !ok || token != "" {
			problems = append(problems, fmt.Sprintf("%s hands the SBOM action a token (github-token: %v); set github-token: '' outside the publishing jobs", label, with["github-token"]))
		}
		if fmt.Sprint(with["upload-artifact"]) != "false" {
			problems = append(problems, fmt.Sprintf("%s uploads the SBOM (upload-artifact: %v); set upload-artifact: false", label, with["upload-artifact"]))
		}
	}
	return problems
}

// stepsOf returns a job's steps as maps.
func stepsOf(job map[string]any) []map[string]any {
	raw, _ := job["steps"].([]any)
	steps := make([]map[string]any, 0, len(raw))
	for _, s := range raw {
		step, _ := s.(map[string]any)
		steps = append(steps, step)
	}
	return steps
}

// signingProblems: publish records the list digest in the step that checks every tag, and only
// after it installs cosign, signs "$IMAGE@$LIST_DIGEST", builds an SPDX SBOM of image@digest,
// attests the build provenance and the SBOM for that digest (pushed to the registry) and verifies
// the signature; all of them name the same digest, the step output of the tag check.
func signingProblems(jobs map[string]any) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	job, _ := jobs[signingJob].(map[string]any)
	steps := stepsOf(job)

	check, listRef := -1, ""
	for i, step := range steps {
		run, _ := step["run"].(string)
		if !strings.Contains(run, "check-release-manifest.sh") {
			continue
		}
		id, _ := step["id"].(string)
		if id == "" || !strings.Contains(run, `echo "list_digest=$first" >> "$GITHUB_OUTPUT"`) {
			add("job %s: the step that checks every tag must have an id and record the list digest every tag names (list_digest=$first)", signingJob)
			continue
		}
		check, listRef = i, "${{ steps."+id+".outputs.list_digest }}"
	}
	if check < 0 {
		add("job %s checks no tag's manifest list, so there is no list digest to sign", signingJob)
		return problems
	}
	image := "${{ steps.image.outputs.name }}"

	found := map[string]int{}
	note := func(what string, i int) {
		if _, seen := found[what]; !seen {
			found[what] = i
		}
	}
	sbomFile := ""
	for i, step := range steps {
		uses, _ := step["uses"].(string)
		run, _ := step["run"].(string)
		with, _ := step["with"].(map[string]any)
		env, _ := step["env"].(map[string]any)
		listEnv := env["LIST_DIGEST"] == listRef && env["IMAGE"] == image
		switch {
		case strings.HasPrefix(uses, "sigstore/cosign-installer@"):
			note("cosign-installer", i)
		case strings.Contains(run, "cosign sign") && strings.Contains(run, `"$CHART@$CHART_DIGEST"`):
			// The chart's signature: judged by chartProblems.
		case strings.Contains(run, "cosign sign"):
			if !listEnv || !strings.Contains(run, `cosign sign --yes "$IMAGE@$LIST_DIGEST"`) {
				add("job %s signs something other than the list digest: want cosign sign --yes \"$IMAGE@$LIST_DIGEST\" with IMAGE %s and LIST_DIGEST %s", signingJob, image, listRef)
				continue
			}
			note("cosign sign", i)
		case strings.Contains(run, "cosign verify"):
			if listEnv && strings.Contains(run, `cosign verify "$IMAGE@$LIST_DIGEST"`) {
				note("cosign verify", i)
			}
		case strings.HasPrefix(uses, "anchore/sbom-action@"):
			if with["image"] != image+"@"+listRef || with["format"] != "spdx-json" {
				add("job %s builds an SBOM of %v as %v, want %s@%s as spdx-json", signingJob, with["image"], with["format"], image, listRef)
				continue
			}
			sbomFile, _ = with["output-file"].(string)
			note("sbom", i)
		case strings.HasPrefix(uses, "actions/attest-build-provenance@"), strings.HasPrefix(uses, "actions/attest@"):
			what := "provenance"
			if strings.HasPrefix(uses, "actions/attest@") {
				what = "sbom attestation"
				if sbomFile == "" || with["sbom-path"] != sbomFile {
					add("job %s attests the SBOM at %v, want the file the SBOM step wrote before it (%q)", signingJob, with["sbom-path"], sbomFile)
					continue
				}
			}
			if with["subject-name"] != image || with["subject-digest"] != listRef || fmt.Sprint(with["push-to-registry"]) != "true" {
				add("job %s attests the %s for %v@%v (push-to-registry %v), want %s@%s pushed to the registry", signingJob, what, with["subject-name"], with["subject-digest"], with["push-to-registry"], image, listRef)
				continue
			}
			note(what, i)
		}
	}
	for _, what := range []string{"cosign-installer", "cosign sign", "sbom", "provenance", "sbom attestation", "cosign verify"} {
		i, ok := found[what]
		switch {
		case !ok:
			add("job %s has no %s step for the list digest", signingJob, what)
		case i < check:
			add("job %s runs its %s step before the tag check that records the list digest", signingJob, what)
		}
	}
	install, okInstall := found["cosign-installer"]
	sign, okSign := found["cosign sign"]
	verify, okVerify := found["cosign verify"]
	if okInstall && okSign && okVerify && (install > sign || sign > verify) {
		add("job %s must install cosign, then sign, then verify", signingJob)
	}
	return problems
}

// chartJob is the one job that pushes and signs the Helm chart.
const chartJob = "publish"

// coreLegOnly is the condition of a step that runs on the core image's leg only.
const coreLegOnly = "matrix.image == 'core'"

// chartPackage is the packaging command: the chart at the VERSION file's version, both version and
// appVersion.
const chartPackage = `helm package deploy/helm/mcp-registry --version "$version" --app-version "$version"`

// chartLints are the lints before the packaging: the ordinary install and the cluster mode.
var chartLints = []string{
	"helm lint --strict deploy/helm/mcp-registry -f deploy/helm/ci/values-smoke.yaml\n",
	"helm lint --strict deploy/helm/mcp-registry -f deploy/helm/ci/values-smoke.yaml -f deploy/helm/ci/values-cluster.yaml\n",
}

// lintsTheChart: run lints the chart with both sets of values before it packages it.
func lintsTheChart(run string) bool {
	before, _, _ := strings.Cut(run, "helm package")
	return !slices.ContainsFunc(chartLints, func(lint string) bool { return !strings.Contains(before, lint) })
}

// chartProblems: only publish pushes the chart, after it verified the image's signature: it installs
// helm, packages the chart at VERSION, pushes it to <registry>/<owner>/charts, signs the digest the
// push reported and verifies that signature, in that order; no other job pushes a chart or logs in
// to a chart registry, and the rehearsal's assembly lints and packages the chart (and pushes nothing).
func chartProblems(jobs map[string]any) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	for _, name := range sortedKeys(jobs) {
		if name == chartJob {
			continue
		}
		job, _ := jobs[name].(map[string]any)
		for _, step := range stepsOf(job) {
			run, _ := step["run"].(string)
			for _, cmd := range []string{"helm push", "helm registry login", "oras push"} {
				if strings.Contains(run, cmd) {
					add("job %s runs %s: only %s pushes the chart", name, cmd, chartJob)
				}
			}
		}
	}

	publish, _ := jobs[chartJob].(map[string]any)
	at := map[string]int{}
	note := func(what string, i int) {
		if _, seen := at[what]; !seen {
			at[what] = i
		}
	}
	pkgID, pushID := "", ""
	for i, step := range stepsOf(publish) {
		uses, _ := step["uses"].(string)
		run, _ := step["run"].(string)
		env, _ := step["env"].(map[string]any)
		id, _ := step["id"].(string)
		switch {
		case strings.Contains(run, `cosign verify "$IMAGE@$LIST_DIGEST"`):
			note("image verify", i)
		case strings.HasPrefix(uses, "azure/setup-helm@"):
			note("setup-helm", i)
		case strings.Contains(run, "helm package"):
			if id == "" || !strings.Contains(run, `version="$(tr -d '[:space:]' < VERSION)"`) || !strings.Contains(run, chartPackage) ||
				!strings.Contains(run, `echo "repo=${IMAGE%/*}/charts"`) || env["IMAGE"] != "${{ steps.image.outputs.name }}" {
				add("job %s packages the chart otherwise than %s with the version read from VERSION, recording repo=${IMAGE%%/*}/charts (IMAGE the lowercased image name) in a step with an id", chartJob, chartPackage)
				continue
			}
			if !lintsTheChart(run) {
				add("job %s packages the chart without linting it with the smoke and the cluster values", chartJob)
			}
			pkgID = id
			note("package", i)
		case strings.Contains(run, "helm push") || strings.Contains(run, "helm registry login"):
			if pkgID == "" || id == "" || !strings.Contains(run, `helm push "$CHART_FILE" "oci://$CHART_REPO"`) ||
				env["CHART_FILE"] != "${{ steps."+pkgID+".outputs.file }}" || env["CHART_REPO"] != "${{ steps."+pkgID+".outputs.repo }}" ||
				!strings.Contains(run, `echo "digest=$digest" >> "$GITHUB_OUTPUT"`) {
				add("job %s pushes something other than the packaged chart to oci://$CHART_REPO, records no digest, or pushes before packaging", chartJob)
				continue
			}
			pushID = id
			note("push", i)
		case strings.Contains(run, "$CHART"):
			chartEnv := pkgID != "" && pushID != "" && env["CHART"] == "${{ steps."+pkgID+".outputs.repo }}/mcp-registry" &&
				env["CHART_DIGEST"] == "${{ steps."+pushID+".outputs.digest }}"
			switch {
			case chartEnv && strings.Contains(run, `cosign sign --yes "$CHART@$CHART_DIGEST"`):
				note("sign", i)
			case chartEnv && strings.Contains(run, `cosign verify "$CHART@$CHART_DIGEST"`):
				note("verify", i)
			case strings.Contains(run, "cosign sign") && !strings.Contains(run, `"$CHART@$CHART_DIGEST"`):
				add("job %s signs the chart otherwise than cosign sign --yes \"$CHART@$CHART_DIGEST\" with the pushed repository and digest", chartJob)
			}
		}
	}
	// The chart deploys the core image: every chart step runs on the core's leg of publish only.
	for _, step := range stepsOf(publish) {
		uses, _ := step["uses"].(string)
		run, _ := step["run"].(string)
		isChart := strings.HasPrefix(uses, "azure/setup-helm@") || strings.Contains(run, "helm ") || strings.Contains(run, "$CHART")
		if isChart && step["if"] != coreLegOnly {
			name, _ := step["name"].(string)
			add("job %s pushes the chart on every leg: its step %q must run only if %s", chartJob, cmp.Or(name, uses), coreLegOnly)
		}
	}
	order := []string{"image verify", "setup-helm", "package", "push", "sign", "verify"}
	descr := map[string]string{
		"image verify": "step that verifies the image's signature", "setup-helm": "helm installer",
		"package": "step that packages the chart", "push": "step that pushes the chart",
		"sign": "step that signs the chart", "verify": "step that verifies the chart's signature",
	}
	last := -1
	for _, what := range order {
		i, ok := at[what]
		switch {
		case !ok:
			add("job %s has no %s", chartJob, descr[what])
		case i < last:
			add("job %s runs its %s too early: the order is %v", chartJob, descr[what], order)
		default:
			last = i
		}
	}

	assemble, _ := jobs["assemble"].(map[string]any)
	installs, packages := false, false
	for _, step := range stepsOf(assemble) {
		uses, _ := step["uses"].(string)
		run, _ := step["run"].(string)
		installs = installs || strings.HasPrefix(uses, "azure/setup-helm@")
		packages = packages || (lintsTheChart(run) && strings.Contains(run, chartPackage))
	}
	if !installs || !packages {
		add("job assemble does not install helm, lint the chart and package it as publish does (%s)", chartPackage)
	}
	return problems
}

// recordStepName is the test job's last step: only a leg that passed everything records what it tested.
const recordStepName = "Record the tested layers and configuration"

// scanProblems: every leg of the test job scans mcp-registry:rc with Grype (anchore/scan-action),
// failing on a critical vulnerability with a fix available, before it records what it tested, and
// a later step that runs even when the scan failed writes the scan's report to the job summary.
func scanProblems(jobs map[string]any) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	job, _ := jobs["test"].(map[string]any)
	steps := stepsOf(job)
	scan, record, report := -1, -1, ""
	for i, step := range steps {
		uses, _ := step["uses"].(string)
		if step["name"] == recordStepName {
			record = i
		}
		if !strings.HasPrefix(uses, "anchore/scan-action@") {
			continue
		}
		with, _ := step["with"].(map[string]any)
		want := map[string]string{"image": "mcp-registry:rc", "fail-build": "true", "severity-cutoff": "critical", "only-fixed": "true"}
		ok := true
		for _, key := range sortedKeys(want) {
			if fmt.Sprint(with[key]) != want[key] {
				add("job test scans with %s: %v, want %s", key, with[key], want[key])
				ok = false
			}
		}
		if ok {
			scan = i
			report, _ = with["output-file"].(string)
		}
	}
	if scan < 0 {
		add("job test scans no candidate with anchore/scan-action (image mcp-registry:rc, fail-build, critical, only-fixed)")
		return problems
	}
	if record < 0 || record != len(steps)-1 || scan > record {
		add("job test must scan before its last step %q", recordStepName)
	}
	summarised := false
	if file := strings.TrimPrefix(report, "${{ runner.temp }}/"); file != report && file != "" {
		for _, step := range steps[scan+1:] {
			run, _ := step["run"].(string)
			cond, _ := step["if"].(string)
			summarised = summarised || (strings.Contains(cond, "!cancelled()") &&
				strings.Contains(run, `"$RUNNER_TEMP/`+file+`"`) && strings.Contains(run, "$GITHUB_STEP_SUMMARY"))
		}
	}
	if !summarised {
		add("job test does not write the scan's report (output-file %q under ${{ runner.temp }}) to $GITHUB_STEP_SUMMARY in a step that runs when the scan failed", report)
	}
	return problems
}

// pinnedUses is a `uses:` line pinned by a full commit SHA with the version in a comment.
var (
	usesLine   = regexp.MustCompile(`^\s*(?:-\s+)?uses:\s*(.*)$`)
	pinnedUses = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+@[0-9a-f]{40} # v\d`)
)

// pinnedActionProblems: every action a workflow uses is pinned by a full commit SHA (a tag or a
// branch can be moved under the workflow) with its version in a comment for people and Dependabot.
func pinnedActionProblems(text string) []string {
	var problems []string
	for n, line := range strings.Split(text, "\n") {
		m := usesLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if !pinnedUses.MatchString(m[1]) {
			problems = append(problems, fmt.Sprintf("line %d uses %q: pin every action by its full commit SHA with the version in a comment (owner/repo@<40 hex> # vX.Y.Z)", n+1, strings.TrimSpace(m[1])))
		}
	}
	return problems
}

// licenceLabel is the OCI label every published image carries: its leg's licence, which the matrix
// sets per image (releaseImages: MIT for the core, LicenseRef-mcp-registry-ee AND MIT for -ee).
const licenceLabel = "org.opencontainers.image.licenses=${{ matrix.licence }}"

// licenceLabelProblems checks that the push-digest job has a metadata-action step setting
// licenceLabel, that each of its image builds takes that step's labels and that its matrix gives
// each image its licence.
func licenceLabelProblems(job map[string]any) []string {
	problems := imageMatrixProblems("push-digest", job, "licence")
	steps, _ := job["steps"].([]any)
	metaIDs := map[string]bool{}
	for _, s := range steps {
		step, _ := s.(map[string]any)
		uses, _ := step["uses"].(string)
		if !strings.HasPrefix(uses, "docker/metadata-action@") {
			continue
		}
		with, _ := step["with"].(map[string]any)
		labels, _ := with["labels"].(string)
		id, _ := step["id"].(string)
		if id != "" && slices.Contains(strings.Split(labels, "\n"), licenceLabel) {
			metaIDs[id] = true
		}
	}
	if len(metaIDs) == 0 {
		problems = append(problems, fmt.Sprintf("job push-digest has no metadata-action step (with an id) whose labels set %s", licenceLabel))
	}
	builds := 0
	for _, s := range steps {
		step, _ := s.(map[string]any)
		uses, _ := step["uses"].(string)
		if !strings.HasPrefix(uses, "docker/build-push-action@") {
			continue
		}
		builds++
		with, _ := step["with"].(map[string]any)
		labels, _ := with["labels"].(string)
		found := false
		for id := range metaIDs {
			found = found || strings.TrimSpace(labels) == "${{ steps."+id+".outputs.labels }}"
		}
		if !found {
			problems = append(problems, fmt.Sprintf("job push-digest builds with labels %q, want the outputs of the metadata-action step that sets %s", labels, licenceLabel))
		}
	}
	if builds == 0 {
		problems = append(problems, "job push-digest builds no image")
	}
	return problems
}

// nativeMatrixProblems checks that a job building ${{ matrix.platform }} runs on ${{ matrix.runner }}
// and that its matrix pairs exactly linux/amd64 with ubuntu-latest and linux/arm64 with ubuntu-24.04-arm,
// once per image (the matrix field image; a matrix without it builds one image).
func nativeMatrixProblems(job map[string]any) []string {
	var problems []string
	if job["runs-on"] != "${{ matrix.runner }}" {
		problems = append(problems, fmt.Sprintf("runs on %v, want ${{ matrix.runner }}", job["runs-on"]))
	}
	strategy, _ := job["strategy"].(map[string]any)
	matrix, _ := strategy["matrix"].(map[string]any)
	include, _ := matrix["include"].([]any)
	seen := map[string]bool{}
	images := map[string]bool{}
	for _, e := range include {
		entry, _ := e.(map[string]any)
		platform, _ := entry["platform"].(string)
		runner, _ := entry["runner"].(string)
		image, _ := entry["image"].(string)
		images[image] = true
		want, known := nativeRunners[platform]
		switch {
		case !known:
			problems = append(problems, fmt.Sprintf("matrix platform %q is not one of %v", platform, sortedKeys(nativeRunners)))
		case runner != want:
			problems = append(problems, fmt.Sprintf("matrix builds %s on %q, want its native runner %q", platform, runner, want))
		case seen[image+" "+platform]:
			problems = append(problems, fmt.Sprintf("matrix lists %s %s twice", image, platform))
		}
		seen[image+" "+platform] = true
	}
	if len(include) != len(nativeRunners)*len(images) || len(matrix) != 1 {
		problems = append(problems, fmt.Sprintf("matrix is %v, want only an include list of one entry per image and platform in %v", matrix, sortedKeys(nativeRunners)))
	}
	return problems
}

func stringList(v any) []string {
	switch v := v.(type) {
	case string:
		return []string{v}
	case []any:
		var out []string
		for _, e := range v {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func TestReleaseWorkflowKeepsThePublishingPrivilegeAndNativeBuilds(t *testing.T) {
	raw, err := os.ReadFile(releaseWorkflowPath)
	if err != nil {
		t.Fatal(err)
	}
	if problems := releaseWorkflowProblems(raw); len(problems) > 0 {
		t.Errorf("%s:\n  %s", releaseWorkflowPath, strings.Join(problems, "\n  "))
	}
}

// releaseJobs parses the real release workflow's jobs.
func releaseJobs(t *testing.T) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(releaseWorkflowPath)
	if err != nil {
		t.Fatal(err)
	}
	var wf map[string]any
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		t.Fatal(err)
	}
	jobs, _ := wf["jobs"].(map[string]any)
	return jobs
}

func TestOnlyPublishMayMintAnOIDCToken(t *testing.T) {
	if problems := oidcProblems(releaseJobs(t)); len(problems) > 0 {
		t.Errorf("%s:\n  %s", releaseWorkflowPath, strings.Join(problems, "\n  "))
	}
}

func TestPublishSignsAndAttestsTheListDigest(t *testing.T) {
	if problems := signingProblems(releaseJobs(t)); len(problems) > 0 {
		t.Errorf("%s:\n  %s", releaseWorkflowPath, strings.Join(problems, "\n  "))
	}
}

func TestOnlyPublishPushesTheChart(t *testing.T) {
	if problems := chartProblems(releaseJobs(t)); len(problems) > 0 {
		t.Errorf("%s:\n  %s", releaseWorkflowPath, strings.Join(problems, "\n  "))
	}
}

// releaseJob is the one job that writes the GitHub Release.
const releaseJob = "github-release"

// githubReleaseProblems: github-release runs after publish (both images out), holds contents: write
// and nothing else, writes the notes with scripts/release-notes.mjs, creates the release or edits
// the one a previous run of the tag created, and builds, pushes, signs and attests nothing.
func githubReleaseProblems(jobs map[string]any) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	job, ok := jobs[releaseJob].(map[string]any)
	if !ok {
		return []string{"release.yml has no " + releaseJob + " job"}
	}
	if needs := stringList(job["needs"]); !slices.Contains(needs, "test") || !slices.Contains(needs, "publish") || !slices.Contains(needs, cliJob) || !slices.Contains(needs, cliAttestJob) {
		add("job %s needs %v, want test, publish, %s and %s (the release follows both published images and the built, attested client CLI)", releaseJob, needs, cliJob, cliAttestJob)
	}
	if perms, _ := job["permissions"].(map[string]any); len(perms) != 1 || perms["contents"] != "write" {
		add("job %s has permissions %v, want exactly contents: write", releaseJob, job["permissions"])
	}
	var runs strings.Builder
	downloads := false
	for _, step := range stepsOf(job) {
		uses, _ := step["uses"].(string)
		if strings.HasPrefix(uses, "actions/download-artifact@") {
			with, _ := step["with"].(map[string]any)
			downloads = downloads || (with["name"] == cliJob && with["path"] == "dist/cli")
		}
		for _, banned := range []string{"docker/", "sigstore/", "azure/setup-helm", "actions/attest", "anchore/"} {
			if strings.HasPrefix(uses, banned) {
				add("job %s uses %s: it builds, pushes, signs and attests nothing", releaseJob, uses)
			}
		}
		run, _ := step["run"].(string)
		for _, banned := range []string{"docker ", "cosign", "helm "} {
			if strings.Contains(run, banned) {
				add("job %s runs %q: it builds, pushes, signs and attests nothing", releaseJob, strings.TrimSpace(banned))
			}
		}
		runs.WriteString(run)
	}
	for _, want := range []string{"scripts/release-notes.mjs", "gh release create", "gh release edit"} {
		if !strings.Contains(runs.String(), want) {
			add("job %s never runs %q (notes from the changelog; create the release, or edit it when a re-run finds it)", releaseJob, want)
		}
	}
	if !downloads {
		add("job %s never downloads the artifact %s into dist/cli (actions/download-artifact, name: %s, path: dist/cli)", releaseJob, cliJob, cliJob)
	}
	text := runs.String()
	if !strings.Contains(text, "sha256sum -c SHA256SUMS") {
		add("job %s never runs \"sha256sum -c SHA256SUMS\" (the downloaded client CLI assets are checked before anything is written)", releaseJob)
	}
	// A new release is created with its assets (gh uploads them to a draft and publishes it once all
	// are there); a re-run uploads before the edit that publishes, so no published release ever
	// announces binaries it does not carry.
	if !strings.Contains(text, "gh release create \"$TAG\" dist/cli/*") {
		add("job %s never runs \"gh release create\" with dist/cli/* (a new release is published only with the client CLI's assets)", releaseJob)
	}
	upload := strings.Index(text, "gh release upload \"$TAG\" dist/cli/* --clobber")
	if upload < 0 {
		add("job %s never runs \"gh release upload\" of dist/cli/* with --clobber (the client CLI's binaries, SHA256SUMS and NOTICES; a re-run replaces them)", releaseJob)
	}
	if edit := strings.Index(text, "gh release edit"); edit >= 0 {
		if upload > edit {
			add("job %s runs \"gh release edit\" before \"gh release upload\": a re-run must replace the assets before the edit that publishes", releaseJob)
		}
		if line, _, _ := strings.Cut(text[edit:], "\n"); !strings.Contains(line, "--draft=false") {
			add("job %s runs \"gh release edit\" without --draft=false (a draft left by a failed create is published only by the edit after the upload)", releaseJob)
		}
	}
	return problems
}

// cliJob builds the client CLI's release assets; github-release attaches them to the Release.
const cliJob = "cli"

// cliProblems: the cli job runs on every event (a rehearsal builds and checks the binaries too), holds
// no write permission, runs make cli-dist, checks the linux/amd64 binary's --version against VERSION
// and that both linux binaries are statically linked, checks the NOTICES are there, and uploads
// dist/cli/ as the artifact cli. It signs and attests nothing (rehearsalStepProblems judges its
// steps like any job outside the publishing ones).
func cliProblems(jobs map[string]any) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	job, ok := jobs[cliJob].(map[string]any)
	if !ok {
		return []string{"release.yml has no " + cliJob + " job (the client CLI's release binaries)"}
	}
	if cond, ok := job["if"]; ok {
		add("job %s runs only if %v: it builds and checks the binaries on every event", cliJob, cond)
	}
	if perms, ok := job["permissions"]; ok {
		if m, _ := perms.(map[string]any); len(m) != 1 || m["contents"] != "read" {
			add("job %s has permissions %v, want none or exactly contents: read", cliJob, perms)
		}
	}
	var runs strings.Builder
	uploads, setupGoUncached := false, false
	for _, step := range stepsOf(job) {
		run, _ := step["run"].(string)
		runs.WriteString(run + "\n")
		uses, _ := step["uses"].(string)
		if strings.HasPrefix(uses, "actions/setup-go@") {
			with, _ := step["with"].(map[string]any)
			setupGoUncached = with["cache"] == false
		}
		if strings.HasPrefix(uses, "actions/upload-artifact@") {
			with, _ := step["with"].(map[string]any)
			uploads = uploads || (with["name"] == cliJob && with["path"] == "dist/cli/")
		}
	}
	if !setupGoUncached {
		add("job %s does not set up Go with cache: false (release binaries are built from the module proxy's checksummed sources, never from a cache another run wrote)", cliJob)
	}
	text := runs.String()
	for _, want := range []string{
		"make cli-dist",
		"version=\"$(tr -d '[:space:]' < VERSION)\"",
		"got=\"$(dist/cli/skills-registry-linux-amd64 --version)\"",
		"[ \"$got\" = \"skills-registry $version\" ] ||",
		"sha256sum -c SHA256SUMS",
		"[ \"$(find dist/cli -type f | wc -l)\" -eq 8 ] ||",
		"dist/cli/skills-registry-linux-amd64 dist/cli/skills-registry-linux-arm64",
		"| grep -q 'statically linked'",
		"dist/cli/NOTICES",
	} {
		if !strings.Contains(text, want) {
			add("job %s never runs %q (build with make cli-dist, check the version against VERSION, both linux binaries statically linked, the NOTICES present, the checksums hold, exactly eight files)", cliJob, want)
		}
	}
	if !uploads {
		add("job %s never uploads dist/cli/ as the artifact %s (actions/upload-artifact, name: %s, path: dist/cli/)", cliJob, cliJob, cliJob)
	}
	return problems
}

// cliAttestJob attests the build provenance of the client CLI's release assets.
const cliAttestJob = "attest-cli"

// cliAttestSubjects are the attested files: every binary and SHA256SUMS (which covers NOTICES).
const cliAttestSubjects = "dist/cli/skills-registry-*\ndist/cli/SHA256SUMS\n"

// cliAttestProblems: attest-cli holds exactly contents: read, id-token: write and attestations:
// write, needs the cli job, downloads the artifact cli into dist/cli, checks SHA256SUMS before it
// attests, attests the build provenance of the binaries and SHA256SUMS by path (nothing pushed to a
// registry), then verifies every attestation bound to the tag; it builds, pushes and signs nothing
// else and reads no other secret.
func cliAttestProblems(jobs map[string]any) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	job, ok := jobs[cliAttestJob].(map[string]any)
	if !ok {
		return []string{"release.yml has no " + cliAttestJob + " job (the client CLI's build provenance)"}
	}
	if needs := stringList(job["needs"]); !slices.Contains(needs, cliJob) {
		add("job %s needs %v, want %s among them (it attests the binaries the cli job built and checked)", cliAttestJob, needs, cliJob)
	}
	if perms, _ := job["permissions"].(map[string]any); len(perms) != 3 || perms["contents"] != "read" {
		add("job %s has permissions %v, want exactly contents: read, id-token: write and attestations: write", cliAttestJob, job["permissions"])
	}
	check, attest, verify, downloads := -1, -1, -1, false
	for i, step := range stepsOf(job) {
		uses, _ := step["uses"].(string)
		run, _ := step["run"].(string)
		with, _ := step["with"].(map[string]any)
		switch {
		case strings.HasPrefix(uses, "actions/download-artifact@"):
			downloads = downloads || (with["name"] == cliJob && with["path"] == "dist/cli")
		case strings.HasPrefix(uses, "actions/attest-build-provenance@"):
			if with["subject-path"] != cliAttestSubjects || with["push-to-registry"] != nil || with["subject-digest"] != nil {
				add("job %s attests subject-path %q (push-to-registry %v, subject-digest %v), want exactly %q and nothing pushed", cliAttestJob, with["subject-path"], with["push-to-registry"], with["subject-digest"], cliAttestSubjects)
				continue
			}
			attest = i
		case strings.HasPrefix(uses, "docker/"), strings.HasPrefix(uses, "sigstore/"), strings.HasPrefix(uses, "azure/setup-helm"), strings.HasPrefix(uses, "anchore/"), strings.HasPrefix(uses, "actions/attest@"):
			add("job %s uses %s: it attests the client CLI's provenance and nothing else", cliAttestJob, uses)
		case strings.Contains(run, "sha256sum -c SHA256SUMS"):
			if check < 0 {
				check = i
			}
		case strings.Contains(run, `gh attestation verify "$file" -R "$REPO" --source-ref "$GITHUB_REF"`):
			verify = i
		}
		for _, banned := range []string{"docker ", "cosign", "helm ", "gh release"} {
			if strings.Contains(run, banned) {
				add("job %s runs %q: it attests the client CLI's provenance and nothing else", cliAttestJob, strings.TrimSpace(banned))
			}
		}
	}
	if !downloads {
		add("job %s never downloads the artifact %s into dist/cli", cliAttestJob, cliJob)
	}
	switch {
	case attest < 0:
		add("job %s never attests the build provenance of the client CLI (actions/attest-build-provenance with subject-path %q)", cliAttestJob, cliAttestSubjects)
	case check < 0 || check > attest:
		add("job %s does not run \"sha256sum -c SHA256SUMS\" before it attests (only the assets the cli job checked are attested)", cliAttestJob)
	case verify < attest:
		add("job %s does not verify every attestation after making it (gh attestation verify \"$file\" -R \"$REPO\" --source-ref \"$GITHUB_REF\")", cliAttestJob)
	}
	return problems
}

// ancestryProblems: on a tag push the test job refuses a commit that is neither on main nor on the
// maintenance branch of the tag's own major (release/2.x for a v2 tag), so a release is never cut
// from a feature branch and a 2.x tag never from main's 3.x line or the other way round.
func ancestryProblems(jobs map[string]any) []string {
	test, _ := jobs["test"].(map[string]any)
	for _, step := range stepsOf(test) {
		run, _ := step["run"].(string)
		if !strings.Contains(run, "git merge-base --is-ancestor") {
			continue
		}
		var problems []string
		if step["if"] != "github.event_name == 'push'" {
			problems = append(problems, fmt.Sprintf("job test runs the ancestry check if %v, want on every tag push", step["if"]))
		}
		for _, want := range []string{`maintenance="release/${version%%.*}.x"`, `for branch in main "$maintenance"; do`, `git merge-base --is-ancestor "$GITHUB_SHA" "origin/$branch"`, "exit 1"} {
			if !strings.Contains(run, want) {
				problems = append(problems, fmt.Sprintf("job test's ancestry check never runs %q (the tagged commit is on main or on release/<major>.x of the tag's major)", want))
			}
		}
		return problems
	}
	return []string{"job test has no ancestry check (git merge-base --is-ancestor)"}
}

// movingTags are publish's metadata-action tags: the exact version always, the moving ones only
// as the step that runs scripts/release-tags.mjs decides.
const movingTags = `type=semver,pattern={{version}}
type=semver,pattern={{major}}.{{minor}},enable=${{ steps.moving.outputs.minor == 'true' }}
type=semver,pattern={{major}},enable=${{ steps.moving.outputs.major == 'true' }}
type=raw,value=latest,enable=${{ steps.moving.outputs.latest == 'true' }}
`

// movingTagProblems: publish decides the moving tags with scripts/release-tags.mjs over every v*
// tag of the repository before its metadata-action step, which switches its own latest off and
// gates X.Y, X and latest on that decision.
func movingTagProblems(jobs map[string]any) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	publish, _ := jobs[signingJob].(map[string]any)
	decided, meta := -1, -1
	for i, step := range stepsOf(publish) {
		uses, _ := step["uses"].(string)
		run, _ := step["run"].(string)
		if step["id"] == "moving" {
			if !strings.Contains(run, "git ls-remote --tags --refs origin 'v*'") || !strings.Contains(run, `node scripts/release-tags.mjs "${TAG#v}"`) || !strings.Contains(run, `"$GITHUB_OUTPUT"`) {
				add("job %s's step moving does not decide the moving tags with scripts/release-tags.mjs over every v* tag (git ls-remote) into its outputs", signingJob)
				continue
			}
			decided = i
		}
		if strings.HasPrefix(uses, "docker/metadata-action@") {
			with, _ := step["with"].(map[string]any)
			if flavor, _ := with["flavor"].(string); strings.TrimSpace(flavor) != "latest=false" {
				add("job %s's metadata-action has flavor %q, want latest=false (it would add latest to every release)", signingJob, flavor)
			}
			if with["tags"] != movingTags {
				add("job %s's metadata-action tags are %q, want %q (only the highest release moves X.Y, X and latest)", signingJob, with["tags"], movingTags)
			}
			meta = i
		}
	}
	switch {
	case decided < 0:
		add("job %s has no step with id moving that runs scripts/release-tags.mjs", signingJob)
	case meta < 0:
		add("job %s has no metadata-action step", signingJob)
	case decided > meta:
		add("job %s decides the moving tags after its metadata-action step", signingJob)
	}
	return problems
}

func TestTheCLIBinariesAreAttested(t *testing.T) {
	if problems := cliAttestProblems(releaseJobs(t)); len(problems) > 0 {
		t.Errorf("%s:\n  %s", releaseWorkflowPath, strings.Join(problems, "\n  "))
	}
}

func TestOnlyTheHighestReleaseMovesTheTags(t *testing.T) {
	if problems := movingTagProblems(releaseJobs(t)); len(problems) > 0 {
		t.Errorf("%s:\n  %s", releaseWorkflowPath, strings.Join(problems, "\n  "))
	}
	if problems := ancestryProblems(releaseJobs(t)); len(problems) > 0 {
		t.Errorf("%s:\n  %s", releaseWorkflowPath, strings.Join(problems, "\n  "))
	}
}

func TestGitHubReleaseOnlyWritesContents(t *testing.T) {
	if problems := githubReleaseProblems(releaseJobs(t)); len(problems) > 0 {
		t.Errorf("%s:\n  %s", releaseWorkflowPath, strings.Join(problems, "\n  "))
	}
}

func TestEveryLegScansTheImage(t *testing.T) {
	if problems := scanProblems(releaseJobs(t)); len(problems) > 0 {
		t.Errorf("%s:\n  %s", releaseWorkflowPath, strings.Join(problems, "\n  "))
	}
}

// Every workflow, not only the release: an action is code that runs with the job's token.
func TestEveryWorkflowActionIsPinnedBySHA(t *testing.T) {
	files, err := filepath.Glob("../.github/workflows/*.y*ml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no workflow files found (%v)", err)
	}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if problems := pinnedActionProblems(string(raw)); len(problems) > 0 {
			t.Errorf("%s:\n  %s", file, strings.Join(problems, "\n  "))
		}
	}
}

// Each mutation of the real file must be refused, with a reason that names what changed. A
// mutation whose text is not found exactly once fails the test, so none of them can silently
// stop mutating anything when the workflow is edited.
func TestReleaseWorkflowGuardRefusesBrokenCopies(t *testing.T) {
	raw, err := os.ReadFile(releaseWorkflowPath)
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	cases := []struct {
		name, old, new, reason string
	}{
		{
			name:   "the test job gets packages: write",
			old:    "  test:\n    name: test (${{ matrix.image }}, ${{ matrix.arch }})\n",
			new:    "  test:\n    name: test (${{ matrix.image }}, ${{ matrix.arch }})\n    permissions:\n      contents: read\n      packages: write\n",
			reason: "job test has permission packages: write",
		},
		{
			name:   "the workflow grants packages: write",
			old:    "permissions:\n  contents: read\n",
			new:    "permissions:\n  contents: read\n  packages: write\n",
			reason: "the workflow permissions are",
		},
		{
			name:   "push-digest may mint an OIDC token",
			old:    "    permissions:\n      contents: read\n      packages: write\n    outputs:\n      digest_core_amd64:",
			new:    "    permissions:\n      contents: read\n      packages: write\n      id-token: write\n    outputs:\n      digest_core_amd64:",
			reason: "job push-digest has permission id-token: write; its write permissions are at most [packages]",
		},
		{
			name:   "push-digest may write attestations",
			old:    "    permissions:\n      contents: read\n      packages: write\n    outputs:\n      digest_core_amd64:",
			new:    "    permissions:\n      contents: read\n      packages: write\n      attestations: write\n    outputs:\n      digest_core_amd64:",
			reason: "only [publish attest-cli] may mint an OIDC token or write an attestation",
		},
		{
			name:   "the test job may mint an OIDC token",
			old:    "  test:\n    name: test (${{ matrix.image }}, ${{ matrix.arch }})\n",
			new:    "  test:\n    name: test (${{ matrix.image }}, ${{ matrix.arch }})\n    permissions:\n      contents: read\n      id-token: write\n",
			reason: "job test has id-token: write; only [publish attest-cli] may mint an OIDC token",
		},
		{
			name:   "the rehearsal's assembly may mint an OIDC token",
			old:    "  assemble:\n    needs: test\n",
			new:    "  assemble:\n    needs: test\n    permissions:\n      id-token: write\n",
			reason: "job assemble has permission id-token: write",
		},
		{
			name:   "github-release gets packages: write",
			old:    "    permissions:\n      contents: write\n",
			new:    "    permissions:\n      contents: write\n      packages: write\n",
			reason: "job github-release has permission packages: write; its write permissions are at most [contents]",
		},
		{
			name:   "github-release runs on every event",
			old:    "  github-release:\n    needs: [test, publish, cli, attest-cli]\n    if: github.event_name == 'push' && github.ref_type == 'tag'\n",
			new:    "  github-release:\n    needs: [test, publish, cli, attest-cli]\n",
			reason: "job github-release runs if",
		},
		{
			name:   "github-release does not wait for the cli job",
			old:    "  github-release:\n    needs: [test, publish, cli, attest-cli]\n",
			new:    "  github-release:\n    needs: [test, publish, attest-cli]\n",
			reason: "job github-release needs [test publish attest-cli], want test, publish, cli and attest-cli",
		},
		{
			name:   "github-release does not wait for the CLI's attestation",
			old:    "  github-release:\n    needs: [test, publish, cli, attest-cli]\n",
			new:    "  github-release:\n    needs: [test, publish, cli]\n",
			reason: "job github-release needs [test publish cli], want test, publish, cli and attest-cli",
		},
		{
			name:   "github-release may mint an OIDC token",
			old:    "    permissions:\n      contents: write\n",
			new:    "    permissions:\n      contents: write\n      id-token: write\n",
			reason: "job github-release has id-token: write; only [publish attest-cli] may mint an OIDC token",
		},
		{
			name:   "the cli job may write attestations",
			old:    "  cli:\n    name: cli (skills-registry binaries)\n",
			new:    "  cli:\n    name: cli (skills-registry binaries)\n    permissions:\n      attestations: write\n",
			reason: "job cli has attestations: write; only [publish attest-cli] may mint",
		},
		{
			name:   "attest-cli runs on every event",
			old:    "  attest-cli:\n    needs: [test, cli]\n    if: github.event_name == 'push' && github.ref_type == 'tag'\n",
			new:    "  attest-cli:\n    needs: [test, cli]\n",
			reason: "job attest-cli runs if",
		},
		{
			name:   "attest-cli does not wait for the cli job",
			old:    "  attest-cli:\n    needs: [test, cli]\n",
			new:    "  attest-cli:\n    needs: [test]\n",
			reason: "job attest-cli needs [test], want cli among them",
		},
		{
			name:   "attest-cli gets contents: write",
			old:    "      contents: read\n      attestations: write\n      id-token: write\n",
			new:    "      contents: write\n      attestations: write\n      id-token: write\n",
			reason: "job attest-cli has permission contents: write",
		},
		{
			name:   "attest-cli gets packages: write",
			old:    "      contents: read\n      attestations: write\n      id-token: write\n",
			new:    "      contents: read\n      attestations: write\n      id-token: write\n      packages: write\n",
			reason: "job attest-cli has permission packages: write; its write permissions are at most [attestations id-token]",
		},
		{
			name:   "attest-cli can no longer mint an OIDC token",
			old:    "      contents: read\n      attestations: write\n      id-token: write\n",
			new:    "      contents: read\n      attestations: write\n",
			reason: "job attest-cli has id-token: <nil>, want write",
		},
		{
			name:   "attest-cli attests without checking the assets",
			old:    "        run: (cd dist/cli && sha256sum -c SHA256SUMS)\n",
			new:    "        run: ls dist/cli\n",
			reason: "job attest-cli does not run \"sha256sum -c SHA256SUMS\" before it attests",
		},
		{
			name:   "attest-cli leaves SHA256SUMS unattested",
			old:    "            dist/cli/skills-registry-*\n            dist/cli/SHA256SUMS\n",
			new:    "            dist/cli/skills-registry-*\n",
			reason: "job attest-cli attests subject-path",
		},
		{
			name:   "attest-cli no longer verifies its attestations",
			old:    "            gh attestation verify \"$file\" -R \"$REPO\" --source-ref \"$GITHUB_REF\" > /dev/null\n",
			new:    "",
			reason: "job attest-cli does not verify every attestation",
		},
		{
			name:   "the ancestry check accepts only main",
			old:    "          for branch in main \"$maintenance\"; do\n",
			new:    "          for branch in main; do\n",
			reason: "job test's ancestry check never runs",
		},
		{
			name:   "the ancestry check takes any maintenance branch",
			old:    "          maintenance=\"release/${version%%.*}.x\"\n",
			new:    "          maintenance=\"release/*\"\n",
			reason: "job test's ancestry check never runs",
		},
		{
			name:   "metadata-action adds latest to every release",
			old:    "          flavor: |\n            latest=false\n",
			new:    "",
			reason: "want latest=false",
		},
		{
			name:   "the major tag moves back on a maintenance release",
			old:    "            type=semver,pattern={{major}},enable=${{ steps.moving.outputs.major == 'true' }}\n",
			new:    "            type=semver,pattern={{major}}\n",
			reason: "only the highest release moves X.Y, X and latest",
		},
		{
			name:   "latest is always published",
			old:    "            type=raw,value=latest,enable=${{ steps.moving.outputs.latest == 'true' }}\n",
			new:    "            type=raw,value=latest\n",
			reason: "only the highest release moves X.Y, X and latest",
		},
		{
			name:   "the moving tags are decided without the repository's tags",
			old:    "          git ls-remote --tags --refs origin 'v*' | awk '{print $2}' > \"$RUNNER_TEMP/tags.txt\"\n",
			new:    "          echo \"v${TAG#v}\" > \"$RUNNER_TEMP/tags.txt\"\n",
			reason: "does not decide the moving tags with scripts/release-tags.mjs",
		},
		{
			name:   "github-release no longer attaches the client CLI",
			old:    "            gh release upload \"$TAG\" dist/cli/* --clobber -R \"$REPO\"\n",
			new:    "",
			reason: "job github-release never runs \"gh release upload\"",
		},
		{
			name:   "github-release creates the release without its assets",
			old:    "gh release create \"$TAG\" dist/cli/* -R",
			new:    "gh release create \"$TAG\" -R",
			reason: "job github-release never runs \"gh release create\" with dist/cli/*",
		},
		{
			name:   "github-release edits the release before uploading on a re-run",
			old:    "            gh release upload \"$TAG\" dist/cli/* --clobber -R \"$REPO\"\n            gh release edit \"$TAG\" -R \"$REPO\" --draft=false --title \"mcp-registry $version\" --notes-file \"$notes\"\n",
			new:    "            gh release edit \"$TAG\" -R \"$REPO\" --draft=false --title \"mcp-registry $version\" --notes-file \"$notes\"\n            gh release upload \"$TAG\" dist/cli/* --clobber -R \"$REPO\"\n",
			reason: "job github-release runs \"gh release edit\" before \"gh release upload\"",
		},
		{
			name:   "github-release leaves a draft from a failed create unpublished",
			old:    " --draft=false --title",
			new:    " --title",
			reason: "job github-release runs \"gh release edit\" without --draft=false",
		},
		{
			name:   "github-release no longer checks the downloaded assets",
			old:    "          # The client CLI's assets as the cli job checked them, before anything is written.\n          (cd dist/cli && sha256sum -c SHA256SUMS)\n",
			new:    "",
			reason: "job github-release never runs \"sha256sum -c SHA256SUMS\"",
		},
		{
			name:   "the cli job no longer compares --version with VERSION",
			old:    "          [ \"$got\" = \"skills-registry $version\" ] ||\n            { echo \"::error::dist/cli/skills-registry-linux-amd64 --version printed '$got', want 'skills-registry $version' (VERSION)\"; exit 1; }\n",
			new:    "",
			reason: "job cli never runs \"[ \\\"$got\\\" = \\\"skills-registry $version\\\" ] ||\"",
		},
		{
			name:   "the cli job no longer checks the checksums",
			old:    "          (cd dist/cli && sha256sum -c SHA256SUMS)\n          [ \"$(find",
			new:    "          [ \"$(find",
			reason: "job cli never runs \"sha256sum -c SHA256SUMS\"",
		},
		{
			name:   "the cli job no longer counts the files",
			old:    "          [ \"$(find dist/cli -type f | wc -l)\" -eq 8 ] ||\n            { echo \"::error::dist/cli holds other than six binaries, NOTICES and SHA256SUMS:\"; ls -l dist/cli; exit 1; }\n",
			new:    "",
			reason: "job cli never runs \"[ \\\"$(find dist/cli -type f | wc -l)\\\" -eq 8 ] ||\"",
		},
		{
			name:   "the cli job restores the Go module cache",
			old:    "          go-version-file: go.mod\n          cache: false\n      - name: Build the binaries, NOTICES and SHA256SUMS\n",
			new:    "          go-version-file: go.mod\n      - name: Build the binaries, NOTICES and SHA256SUMS\n",
			reason: "job cli does not set up Go with cache: false",
		},
		{
			name:   "github-release does not download the client CLI",
			old:    "          name: cli\n          path: dist/cli\n      - name: Create or update the GitHub Release\n",
			new:    "          name: cli\n          path: dist\n      - name: Create or update the GitHub Release\n",
			reason: "job github-release never downloads the artifact cli",
		},
		{
			name:   "attest-cli does not download the client CLI",
			old:    "          name: cli\n          path: dist/cli\n      - name: The assets are the ones the cli job checked\n",
			new:    "          name: cli\n          path: dist\n      - name: The assets are the ones the cli job checked\n",
			reason: "job attest-cli never downloads the artifact cli into dist/cli",
		},
		{
			name:   "the cli job gets contents: write",
			old:    "  cli:\n    name: cli (skills-registry binaries)\n",
			new:    "  cli:\n    name: cli (skills-registry binaries)\n    permissions:\n      contents: write\n",
			reason: "job cli has permission contents: write",
		},
		{
			name:   "the cli job runs only on a tag push",
			old:    "  cli:\n    name: cli (skills-registry binaries)\n",
			new:    "  cli:\n    name: cli (skills-registry binaries)\n    if: github.event_name == 'push' && github.ref_type == 'tag'\n",
			reason: "job cli runs only if",
		},
		{
			name:   "the cli job no longer runs make cli-dist",
			old:    "        run: make cli-dist\n",
			new:    "        run: make go-build-cli\n",
			reason: "job cli never runs \"make cli-dist\"",
		},
		{
			name:   "the cli job no longer checks that the linux binaries are static",
			old:    "file \"$bin\" | grep -q 'statically linked'",
			new:    "file \"$bin\"",
			reason: "job cli never runs \"| grep -q 'statically linked'\"",
		},
		{
			name:   "the cli job no longer checks the NOTICES",
			old:    "          grep -q '^golang.org/x/term ' dist/cli/NOTICES ||\n            { echo \"::error::dist/cli/NOTICES does not list the modules the binaries link\"; exit 1; }\n",
			new:    "",
			reason: "job cli never runs \"dist/cli/NOTICES\"",
		},
		{
			name:   "the cli job no longer uploads its binaries",
			old:    "          name: cli\n          path: dist/cli/\n",
			new:    "          name: cli\n          path: bin/\n",
			reason: "job cli never uploads dist/cli/ as the artifact cli",
		},
		{
			name:   "the test job gets contents: write",
			old:    "  test:\n    name: test (${{ matrix.image }}, ${{ matrix.arch }})\n",
			new:    "  test:\n    name: test (${{ matrix.image }}, ${{ matrix.arch }})\n    permissions:\n      contents: write\n",
			reason: "job test has permission contents: write",
		},
		{
			name:   "publish gets contents: write",
			old:    "      contents: read\n      packages: write\n      id-token: write\n",
			new:    "      contents: write\n      packages: write\n      id-token: write\n",
			reason: "job publish has permission contents: write",
		},
		{
			name:   "publish gets artifact-metadata: write",
			old:    "      id-token: write\n      attestations: write\n",
			new:    "      id-token: write\n      attestations: write\n      artifact-metadata: write\n",
			reason: "job publish has permission artifact-metadata: write",
		},
		{
			name:   "publish can no longer mint an OIDC token",
			old:    "      id-token: write\n      attestations: write\n",
			new:    "      attestations: write\n",
			reason: "job publish has id-token: <nil>, want write",
		},
		{
			name:   "the tag check no longer records the list digest",
			old:    "          echo \"list_digest=$first\" >> \"$GITHUB_OUTPUT\"\n",
			new:    "",
			reason: "record the list digest every tag names",
		},
		{
			name:   "publish signs a tag instead of the list digest",
			old:    "cosign sign --yes \"$IMAGE@$LIST_DIGEST\"",
			new:    "cosign sign --yes \"$IMAGE:latest\"",
			reason: "signs something other than the list digest",
		},
		{
			name:   "publish signs nothing",
			old:    "      - name: Sign the manifest list (cosign, keyless)\n        env:\n          IMAGE: ${{ steps.image.outputs.name }}\n          LIST_DIGEST: ${{ steps.list.outputs.list_digest }}\n        run: cosign sign --yes \"$IMAGE@$LIST_DIGEST\"\n",
			new:    "",
			reason: "job publish has no cosign sign step",
		},
		{
			name:   "the provenance names a platform digest",
			old:    "attest-build-provenance@4d101475d8b20a2381f78447822ac1eab6504dd8 # v4.2.2\n        with:\n          subject-name: ${{ steps.image.outputs.name }}\n          subject-digest: ${{ steps.list.outputs.list_digest }}\n",
			new:    "attest-build-provenance@4d101475d8b20a2381f78447822ac1eab6504dd8 # v4.2.2\n        with:\n          subject-name: ${{ steps.image.outputs.name }}\n          subject-digest: ${{ needs.push-digest.outputs.digest_amd64 }}\n",
			reason: "attests the provenance for",
		},
		{
			name:   "the SBOM attestation stays off the registry",
			old:    "          sbom-path: ${{ runner.temp }}/sbom.spdx.json\n          push-to-registry: true\n",
			new:    "          sbom-path: ${{ runner.temp }}/sbom.spdx.json\n          push-to-registry: false\n",
			reason: "attests the sbom attestation for",
		},
		{
			name:   "the SBOM attestation takes another file",
			old:    "          sbom-path: ${{ runner.temp }}/sbom.spdx.json\n",
			new:    "          sbom-path: sbom.json\n",
			reason: "attests the SBOM at sbom.json",
		},
		{
			name:   "the published SBOM describes a tag",
			old:    "          image: ${{ steps.image.outputs.name }}@${{ steps.list.outputs.list_digest }}\n",
			new:    "          image: ${{ steps.image.outputs.name }}:latest\n",
			reason: "builds an SBOM of ${{ steps.image.outputs.name }}:latest",
		},
		{
			name:   "publish no longer verifies the signature",
			old:    "cosign verify \"$IMAGE@$LIST_DIGEST\"",
			new:    "cosign verify \"$IMAGE:latest\"",
			reason: "job publish has no cosign verify step",
		},
		{
			name:   "the rehearsal signs",
			old:    "        run: cosign version\n",
			new:    "        run: cosign sign --yes \"$IMAGE@sha256:0\"\n",
			reason: "runs cosign sign: only publish signs or attests",
		},
		{
			name:   "the rehearsal attests",
			old:    "      - name: The SBOM is SPDX and lists packages\n",
			new:    "      - uses: actions/attest@1e69f48acb82d1966a394da916b4c1698aa569d6 # v4.2.2\n        with:\n          subject-path: x\n      - name: The SBOM is SPDX and lists packages\n",
			reason: "only publish attests",
		},
		{
			name:   "the rehearsal's SBOM action gets the workflow token",
			old:    "          github-token: ''\n",
			new:    "",
			reason: "hands the SBOM action a token",
		},
		{
			name:   "the rehearsal uploads its SBOM",
			old:    "          github-token: ''\n          upload-artifact: false\n",
			new:    "          github-token: ''\n          upload-artifact: true\n",
			reason: "uploads the SBOM (upload-artifact: true)",
		},
		{
			name:   "the rehearsal pushes the chart",
			old:    "          echo \"packaged mcp-registry-$version.tgz\"\n",
			new:    "          helm push \"$RUNNER_TEMP/chart/mcp-registry-$version.tgz\" oci://ghcr.io/x/charts\n",
			reason: "job assemble runs helm push: only publish pushes the chart",
		},
		{
			name:   "the test job logs in to a chart registry",
			old:    "        run: node scripts/check-release-version.mjs --rehearsal\n",
			new:    "        run: helm registry login ghcr.io --username x --password-stdin < /dev/null\n",
			reason: "job test runs helm registry login",
		},
		{
			name:   "the rehearsal no longer packages the chart at VERSION",
			old:    "          helm package deploy/helm/mcp-registry --version \"$version\" --app-version \"$version\" --destination \"$RUNNER_TEMP/chart\"\n          meta=",
			new:    "          helm package deploy/helm/mcp-registry --destination \"$RUNNER_TEMP/chart\"\n          meta=",
			reason: "job assemble does not install helm, lint the chart and package it",
		},
		{
			name:   "the rehearsal does not lint the cluster mode",
			old:    "          helm lint --strict deploy/helm/mcp-registry -f deploy/helm/ci/values-smoke.yaml -f deploy/helm/ci/values-cluster.yaml\n          helm package deploy/helm/mcp-registry --version \"$version\" --app-version \"$version\" --destination \"$RUNNER_TEMP/chart\"\n          meta=",
			new:    "          helm package deploy/helm/mcp-registry --version \"$version\" --app-version \"$version\" --destination \"$RUNNER_TEMP/chart\"\n          meta=",
			reason: "job assemble does not install helm, lint the chart and package it",
		},
		{
			name:   "publish does not lint the cluster mode",
			old:    "          helm lint --strict deploy/helm/mcp-registry -f deploy/helm/ci/values-smoke.yaml -f deploy/helm/ci/values-cluster.yaml\n          helm package deploy/helm/mcp-registry --version \"$version\" --app-version \"$version\" --destination \"$RUNNER_TEMP/chart\"\n          file=",
			new:    "          helm package deploy/helm/mcp-registry --version \"$version\" --app-version \"$version\" --destination \"$RUNNER_TEMP/chart\"\n          file=",
			reason: "job publish packages the chart without linting it",
		},
		{
			name:   "the chart is packaged at another version",
			old:    "          helm package deploy/helm/mcp-registry --version \"$version\" --app-version \"$version\" --destination \"$RUNNER_TEMP/chart\"\n          file=",
			new:    "          helm package deploy/helm/mcp-registry --destination \"$RUNNER_TEMP/chart\"\n          file=",
			reason: "job publish packages the chart otherwise than",
		},
		{
			name:   "the chart is pushed elsewhere",
			old:    "          helm push \"$CHART_FILE\" \"oci://$CHART_REPO\" 2>&1",
			new:    "          helm push \"$CHART_FILE\" \"oci://ghcr.io/someone-else/charts\" 2>&1",
			reason: "job publish pushes something other than the packaged chart",
		},
		{
			name:   "the chart is signed by a tag",
			old:    "cosign sign --yes \"$CHART@$CHART_DIGEST\"",
			new:    "cosign sign --yes \"$CHART:latest\"",
			reason: "job publish signs the chart otherwise than",
		},
		{
			name:   "the chart's signature names another digest",
			old:    "          CHART_DIGEST: ${{ steps.chartpush.outputs.digest }}\n        run: cosign sign",
			new:    "          CHART_DIGEST: ${{ steps.chart.outputs.file }}\n        run: cosign sign",
			reason: "job publish has no step that signs the chart",
		},
		{
			name:   "the chart's signature is not verified",
			old:    "cosign verify \"$CHART@$CHART_DIGEST\"",
			new:    "cosign verify \"$CHART:latest\"",
			reason: "job publish has no step that verifies the chart's signature",
		},
		{
			name:   "the rehearsal's helm installer gets the workflow token",
			old:    "          token: ''\n",
			new:    "",
			reason: "hands the helm installer a token",
		},
		{
			name:   "the scan no longer fails the leg",
			old:    "          fail-build: true\n",
			new:    "          fail-build: false\n",
			reason: "job test scans with fail-build: false, want true",
		},
		{
			name:   "the scan reports any critical vulnerability, fixed or not",
			old:    "          only-fixed: true\n",
			new:    "          only-fixed: false\n",
			reason: "job test scans with only-fixed: false, want true",
		},
		{
			name:   "the scan looks at another image",
			old:    "          image: mcp-registry:rc\n",
			new:    "          image: debian:bookworm-slim\n",
			reason: "job test scans with image: debian:bookworm-slim",
		},
		{
			name:   "the scan's report is lost when it fails",
			old:    "        if: ${{ !cancelled() && steps.scan.outcome != 'skipped' }}\n",
			new:    "",
			reason: "does not write the scan's report",
		},
		{
			name:   "an action is pinned by a tag",
			old:    "uses: anchore/scan-action@11983a512817154c80a9db660c1a184be7513ed6 # v7.4.3",
			new:    "uses: anchore/scan-action@v7.4.3",
			reason: "uses \"anchore/scan-action@v7.4.3\": pin every action",
		},
		{
			name:   "an action pin loses its version comment",
			old:    "uses: sigstore/cosign-installer@881c63bd87e38389154debd8331404ce7ca8a3ab # v4.1.4\n      - name: Sign",
			new:    "uses: sigstore/cosign-installer@881c63bd87e38389154debd8331404ce7ca8a3ab\n      - name: Sign",
			reason: "pin every action by its full commit SHA with the version in a comment",
		},
		{
			name:   "publish loses its tag-push condition",
			old:    "  publish:\n    needs: [test, push-digest]\n    if: github.event_name == 'push' && github.ref_type == 'tag'\n",
			new:    "  publish:\n    needs: [test, push-digest]\n",
			reason: "job publish runs if",
		},
		{
			name:   "publish runs on any push, not only a tag",
			old:    "  publish:\n    needs: [test, push-digest]\n    if: github.event_name == 'push' && github.ref_type == 'tag'\n",
			new:    "  publish:\n    needs: [test, push-digest]\n    if: github.event_name == 'push'\n",
			reason: "job publish runs if \"github.event_name == 'push'\"",
		},
		{
			name:   "push-digest runs on every event",
			old:    "  push-digest:\n    needs: test\n    if: github.event_name == 'push' && github.ref_type == 'tag'\n",
			new:    "  push-digest:\n    needs: test\n    if: always()\n",
			reason: "job push-digest runs if \"always()\"",
		},
		{
			name:   "publish no longer needs the test job",
			old:    "  publish:\n    needs: [test, push-digest]\n",
			new:    "  publish:\n    needs: [push-digest]\n",
			reason: "job publish needs [push-digest], want the test job",
		},
		{
			name:   "a push of a branch counts as a release",
			old:    "  push:\n    tags: ['v*']\n",
			new:    "  push:\n    branches: [main]\n    tags: ['v*']\n",
			reason: "on.push is",
		},
		{
			name:   "QEMU comes back",
			old:    "      - uses: docker/setup-buildx-action@f87e5991a6d7451dcb8d9637bfbc97413f497069 # v4.4.1\n      # The candidate",
			new:    "      - uses: docker/setup-qemu-action@99012661954931238ded8c8b007157a8430204e1 # v4.4.0\n      - uses: docker/setup-buildx-action@f87e5991a6d7451dcb8d9637bfbc97413f497069 # v4.4.1\n      # The candidate",
			reason: "mentions setup-qemu-action",
		},
		{
			name:   "the candidate is built for both platforms in one build",
			old:    "          platforms: ${{ matrix.platform }}\n          load: true\n",
			new:    "          platforms: linux/amd64,linux/arm64\n          load: true\n",
			reason: "builds for platforms linux/amd64,linux/arm64",
		},
		{
			name:   "arm64 is tested on an amd64 runner",
			old:    "            target: runtime-ee\n            arch: arm64\n            platform: linux/arm64\n            runner: ubuntu-24.04-arm\n    # One output per image",
			new:    "            target: runtime-ee\n            arch: arm64\n            platform: linux/arm64\n            runner: ubuntu-latest\n    # One output per image",
			reason: "matrix builds linux/arm64 on \"ubuntu-latest\", want its native runner \"ubuntu-24.04-arm\"",
		},
		{
			name:   "an image is run under emulation",
			old:    "docker run --rm mcp-registry:rc \"${cli[@]}\" --version",
			new:    "docker run --rm --platform linux/arm64 mcp-registry:rc \"${cli[@]}\" --version",
			reason: "runs a command with --platform",
		},
		{
			name:   "the test job reads a secret",
			old:    "      - name: The image prints the version from the VERSION file\n        env:\n",
			new:    "      - name: The image prints the version from the VERSION file\n        env:\n          LEAK: ${{ secrets.GITHUB_TOKEN }}\n",
			reason: "job test mentions secrets.",
		},
		{
			name:   "the test job pushes its candidate",
			old:    "          load: true\n          push: false\n",
			new:    "          load: true\n          push: true\n",
			reason: "may push (push: true",
		},
		{
			name:   "a pull_request_target trigger is added",
			old:    "  workflow_dispatch:\n",
			new:    "  workflow_dispatch:\n  pull_request_target:\n",
			reason: "trigger pull_request_target",
		},
		{
			name:   "a workflow_call trigger is added",
			old:    "  workflow_dispatch:\n",
			new:    "  workflow_dispatch:\n  workflow_call:\n",
			reason: "trigger workflow_call",
		},
		{
			name:   "a workflow_run trigger is added",
			old:    "  workflow_dispatch:\n",
			new:    "  workflow_dispatch:\n  workflow_run:\n    workflows: [ci]\n    types: [completed]\n",
			reason: "trigger workflow_run",
		},
		{
			name:   "a schedule trigger is added",
			old:    "  workflow_dispatch:\n",
			new:    "  workflow_dispatch:\n  schedule:\n    - cron: '0 3 * * *'\n",
			reason: "trigger schedule",
		},
		{
			name:   "the workflow env reads a secret",
			old:    "\nenv:\n",
			new:    "\nenv:\n  T: ${{ secrets.X }}\n",
			reason: "the workflow's env mentions secrets.",
		},
		{
			name:   "the workflow defaults read the workflow token",
			old:    "defaults:\n  run:\n    shell: bash\n",
			new:    "defaults:\n  run:\n    shell: bash\n    working-directory: ${{ github.token }}\n",
			reason: "the workflow's defaults mentions github.token",
		},
		{
			name:   "the rehearsal's assembly hands a step the workflow token",
			old:    "      - name: Dry assembly of a manifest list from the reference image\n",
			new:    "      - name: Dry assembly of a manifest list from the reference image\n        env:\n          GH: ${{ secrets.GITHUB_TOKEN }}\n",
			reason: "job assemble mentions secrets.",
		},
		{
			name:   "the rehearsal's assembly gets write-all",
			old:    "  assemble:\n    needs: test\n",
			new:    "  assemble:\n    needs: test\n    permissions: write-all\n",
			reason: "job assemble sets permissions to write-all",
		},
		{
			name:   "the test job gets read-all",
			old:    "  test:\n    name: test (${{ matrix.image }}, ${{ matrix.arch }})\n",
			new:    "  test:\n    name: test (${{ matrix.image }}, ${{ matrix.arch }})\n    permissions: read-all\n",
			reason: "job test sets permissions to read-all",
		},
		{
			name:   "the test job may read actions",
			old:    "  test:\n    name: test (${{ matrix.image }}, ${{ matrix.arch }})\n",
			new:    "  test:\n    name: test (${{ matrix.image }}, ${{ matrix.arch }})\n    permissions:\n      contents: read\n      actions: read\n",
			reason: "job test has permission actions: read",
		},
		{
			name:   "the rehearsal's assembly pushes",
			old:    "docker buildx imagetools create --dry-run",
			new:    "docker buildx imagetools create",
			reason: "job assemble step \"Dry assembly of a manifest list from the reference image\" pushes to a registry",
		},
		{
			name:   "the pushed image loses its licence label",
			old:    "          labels: |\n            org.opencontainers.image.licenses=${{ matrix.licence }}\n",
			new:    "",
			reason: "whose labels set org.opencontainers.image.licenses=${{ matrix.licence }}",
		},
		{
			name:   "the pushed image is labelled with another licence",
			old:    "            org.opencontainers.image.licenses=${{ matrix.licence }}\n",
			new:    "            org.opencontainers.image.licenses=NOASSERTION\n",
			reason: "whose labels set org.opencontainers.image.licenses=${{ matrix.licence }}",
		},
		{
			name:   "the enterprise image is labelled MIT alone",
			old:    "            suffix: -ee\n            licence: LicenseRef-mcp-registry-ee AND MIT\n            arch: amd64\n",
			new:    "            suffix: -ee\n            licence: MIT\n            arch: amd64\n",
			reason: "job push-digest: matrix image ee has licence MIT, want \"LicenseRef-mcp-registry-ee AND MIT\"",
		},
		{
			name:   "the core image is labelled with the enterprise licence",
			old:    "            suffix: ''\n            licence: MIT\n            arch: arm64\n",
			new:    "            suffix: ''\n            licence: LicenseRef-mcp-registry-ee AND MIT\n            arch: arm64\n",
			reason: "job push-digest: matrix image core has licence LicenseRef-mcp-registry-ee AND MIT, want \"MIT\"",
		},
		{
			name:   "the core leg of the test job builds the enterprise target",
			old:    "          - image: core\n            target: runtime\n            arch: amd64\n",
			new:    "          - image: core\n            target: runtime-ee\n            arch: amd64\n",
			reason: "job test: matrix image core has target runtime-ee, want \"runtime\"",
		},
		{
			name:   "the enterprise image is not tested on arm64",
			old:    "          - image: ee\n            target: runtime-ee\n            arch: arm64\n            platform: linux/arm64\n            runner: ubuntu-24.04-arm\n    # One output",
			new:    "    # One output",
			reason: "job test: the matrix lists image ee linux/arm64 0 times, want once",
		},
		{
			name:   "the enterprise image is not published",
			old:    "          - image: ee\n            suffix: -ee\n    permissions:\n",
			new:    "    permissions:\n",
			reason: "job publish: the matrix lists image ee  0 times, want once",
		},
		{
			name:   "push-digest pushes the enterprise image under the core's name",
			old:    "          name=\"${IMAGE}${SUFFIX}\"\n          echo \"name=${name,,}\" >> \"$GITHUB_OUTPUT\"\n      - uses: docker/login-action@8aa5831fb8d48d8f76594c7ddde61ae58019f550 # v4.8.0\n        with:\n          registry: ghcr.io\n          username: ${{ github.actor }}\n          password: ${{ secrets.GITHUB_TOKEN }}\n      # The OCI labels",
			new:    "          name=\"${IMAGE}\"\n          echo \"name=${name,,}\" >> \"$GITHUB_OUTPUT\"\n      - uses: docker/login-action@8aa5831fb8d48d8f76594c7ddde61ae58019f550 # v4.8.0\n        with:\n          registry: ghcr.io\n          username: ${{ github.actor }}\n          password: ${{ secrets.GITHUB_TOKEN }}\n      # The OCI labels",
			reason: "job push-digest names its image otherwise",
		},
		{
			name:   "push-digest builds the default target",
			old:    "          target: ${{ matrix.target }}\n          platforms: ${{ matrix.platform }}\n          labels:",
			new:    "          target: runtime\n          platforms: ${{ matrix.platform }}\n          labels:",
			reason: "job push-digest builds target runtime, want ${{ matrix.target }}",
		},
		{
			name:   "the two images share a cache scope",
			old:    "          cache-to: type=gha,mode=max,scope=rc-${{ matrix.image }}-${{ matrix.arch }},ignore-error=true\n",
			new:    "          cache-to: type=gha,mode=max,scope=rc-${{ matrix.arch }},ignore-error=true\n",
			reason: "job test writes the cache",
		},
		{
			name:   "the edition check runs only for the core",
			old:    "      - name: The image is its edition and holds nothing of the other\n",
			new:    "      - name: The image is its edition and holds nothing of the other\n        if: matrix.image == 'core'\n",
			reason: "job test runs its edition check only if",
		},
		{
			name:   "the compose smoke does not know the leg's edition",
			old:    "          SMOKE_EDITION: ${{ matrix.image }}\n",
			new:    "",
			reason: "job test has no compose smoke of its leg's image",
		},
		{
			name:   "the quick start smoke runs only for the core",
			old:    "      - name: Smoke test, quick start (prebuilt image)\n",
			new:    "      - name: Smoke test, quick start (prebuilt image)\n        if: matrix.image == 'core'\n",
			reason: "job test runs its quick start smoke only if",
		},
		{
			name:   "the enterprise leg pushes the chart too",
			old:    "      - name: Push the chart\n        id: chartpush\n        if: matrix.image == 'core'\n",
			new:    "      - name: Push the chart\n        id: chartpush\n",
			reason: "job publish pushes the chart on every leg",
		},
		{
			name:   "the push ignores the metadata labels",
			old:    "          labels: ${{ steps.meta.outputs.labels }}\n",
			new:    "",
			reason: "job push-digest builds with labels \"\"",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if n := strings.Count(src, c.old); n != 1 {
				t.Fatalf("the text to mutate occurs %d times in %s, want once: %q", n, releaseWorkflowPath, c.old)
			}
			problems := releaseWorkflowProblems([]byte(strings.Replace(src, c.old, c.new, 1)))
			if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, c.reason) }) {
				t.Errorf("the broken copy was not refused for %q; problems: %q", c.reason, problems)
			}
		})
	}
}

// The Dockerfile labels the runtime image with the licence too, so a local build (make
// compat-image, docker compose build) carries it as the published image does.
func TestTheImageIsLabelledWithTheMITLicence(t *testing.T) {
	raw, err := os.ReadFile("../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	if got := stageLicence(string(raw), "runtime"); got != "MIT" {
		t.Errorf(`the Dockerfile labels the runtime image org.opencontainers.image.licenses=%q, want "MIT"`, got)
	}
	if got := stageLicence(string(raw), "runtime-ee"); got != releaseImages["ee"].licence {
		t.Errorf(`the Dockerfile labels the runtime-ee image org.opencontainers.image.licenses=%q, want %q`, got, releaseImages["ee"].licence)
	}
}

// licenceInStage is the value of a licence LABEL line.
var licenceInStage = regexp.MustCompile(`org\.opencontainers\.image\.licenses="([^"]*)"`)

// stageLicence is the licence label an image built to the stage carries: the last one set along its
// chain of FROM stages (the stage itself last).
func stageLicence(dockerfile, stage string) string {
	byName := map[string]dockerStage{}
	for _, st := range dockerStages(dockerfile) {
		byName[st.name] = st
	}
	var chain []dockerStage
	for name := stage; ; {
		st, ok := byName[name]
		if !ok || slices.ContainsFunc(chain, func(c dockerStage) bool { return c.name == name }) {
			break
		}
		chain = append([]dockerStage{st}, chain...)
		name = st.deps[0]
	}
	licence := ""
	for _, st := range chain {
		for _, m := range licenceInStage.FindAllStringSubmatch(st.text, -1) {
			licence = m[1]
		}
	}
	return licence
}

// releaseImage is one image a release publishes: the Dockerfile target it is built from, the suffix
// of its name (ghcr.io/<owner>/<repo><suffix>) and its licence label.
type releaseImage struct{ target, suffix, licence string }

// releaseImages are the two images: the core (MIT) and the enterprise edition (owner decisions 4 and
// 5 of 2.5.0). Every leg of the test and push-digest jobs builds one of them for one platform, and
// publish has one leg per image.
var releaseImages = map[string]releaseImage{
	"core": {target: "runtime", suffix: "", licence: "MIT"},
	"ee":   {target: "runtime-ee", suffix: "-ee", licence: "LicenseRef-mcp-registry-ee AND MIT"},
}

// matrixEntries returns a job's matrix include list as maps.
func matrixEntries(job map[string]any) []map[string]any {
	strategy, _ := job["strategy"].(map[string]any)
	matrix, _ := strategy["matrix"].(map[string]any)
	include, _ := matrix["include"].([]any)
	out := make([]map[string]any, 0, len(include))
	for _, e := range include {
		entry, _ := e.(map[string]any)
		out = append(out, entry)
	}
	return out
}

// imageMatrixProblems: every entry of the job's matrix names an image of releaseImages with that
// image's target, suffix and licence (those of the keys the job's matrix carries), and every image
// appears exactly once per platform (or exactly once, for a job without platforms).
func imageMatrixProblems(name string, job map[string]any, keys ...string) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	seen := map[string]int{}
	for _, entry := range matrixEntries(job) {
		image := fmt.Sprint(entry["image"])
		want, ok := releaseImages[image]
		if !ok {
			add("job %s: matrix image %q is not one of %v", name, image, sortedKeys(releaseImages))
			continue
		}
		values := map[string]string{"target": want.target, "suffix": want.suffix, "licence": want.licence}
		for _, key := range keys {
			if got, ok := entry[key]; !ok || fmt.Sprint(got) != values[key] {
				add("job %s: matrix image %s has %s %v, want %q", name, image, key, entry[key], values[key])
			}
		}
		platform, _ := entry["platform"].(string)
		seen[image+" "+platform]++
	}
	platforms := []string{""}
	if slices.ContainsFunc(matrixEntries(job), func(e map[string]any) bool { return e["platform"] != nil }) {
		platforms = sortedKeys(nativeRunners)
	}
	for _, image := range sortedKeys(releaseImages) {
		for _, platform := range platforms {
			if n := seen[image+" "+platform]; n != 1 {
				add("job %s: the matrix lists image %s %s %d times, want once", name, image, platform, n)
			}
		}
	}
	return problems
}

// cacheScope is the cache scope of a leg: one per image and architecture, written by test, read by
// push-digest.
const cacheScope = "rc-${{ matrix.image }}-${{ matrix.arch }}"

// imageNameProblems: the step with id image derives the lowercased name of the leg's image from the
// workflow's IMAGE and the matrix suffix.
func imageNameProblems(name string, job map[string]any) []string {
	for _, step := range stepsOf(job) {
		if step["id"] != "image" {
			continue
		}
		run, _ := step["run"].(string)
		env, _ := step["env"].(map[string]any)
		if env["SUFFIX"] == "${{ matrix.suffix }}" && strings.Contains(run, `name="${IMAGE}${SUFFIX}"`) &&
			strings.Contains(run, `echo "name=${name,,}" >> "$GITHUB_OUTPUT"`) {
			return nil
		}
		return []string{fmt.Sprintf("job %s names its image otherwise than ${IMAGE}${SUFFIX} lowercased (SUFFIX ${{ matrix.suffix }})", name)}
	}
	return []string{fmt.Sprintf("job %s has no step with id image", name)}
}

// bothImagesProblems: the test and push-digest jobs build every image for every platform from its
// target with its cache scope; every leg of test runs, unconditionally, the --version check, the scan,
// the edition check, the quick start smoke and the compose smoke (with its edition) on its image;
// push-digest and publish name the leg's image; publish has one leg per image.
func bothImagesProblems(jobs map[string]any) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	test, _ := jobs["test"].(map[string]any)
	digest, _ := jobs["push-digest"].(map[string]any)
	publish, _ := jobs["publish"].(map[string]any)
	problems = append(problems, imageMatrixProblems("test", test, "target")...)
	problems = append(problems, imageMatrixProblems("push-digest", digest, "target", "suffix", "licence")...)
	problems = append(problems, imageMatrixProblems("publish", publish, "suffix")...)
	problems = append(problems, imageNameProblems("push-digest", digest)...)
	problems = append(problems, imageNameProblems("publish", publish)...)

	for _, name := range []string{"test", "push-digest"} {
		job, _ := jobs[name].(map[string]any)
		builds := 0
		for _, step := range stepsOf(job) {
			uses, _ := step["uses"].(string)
			if !strings.HasPrefix(uses, "docker/build-push-action@") {
				continue
			}
			builds++
			with, _ := step["with"].(map[string]any)
			if with["target"] != "${{ matrix.target }}" {
				add("job %s builds target %v, want ${{ matrix.target }}", name, with["target"])
			}
			if from, _ := with["cache-from"].(string); from != "type=gha,scope="+cacheScope {
				add("job %s reads the cache %q, want type=gha,scope=%s", name, from, cacheScope)
			}
			to, _ := with["cache-to"].(string)
			if name == "test" && to != "type=gha,mode=max,scope="+cacheScope+",ignore-error=true" {
				add("job test writes the cache %q, want type=gha,mode=max,scope=%s,ignore-error=true", to, cacheScope)
			}
		}
		if builds != 1 {
			add("job %s has %d image builds, want one", name, builds)
		}
	}

	checks := map[string]func(step map[string]any, run string) bool{
		"--version check": func(_ map[string]any, run string) bool {
			return strings.Contains(run, `docker run --rm mcp-registry:rc "${cli[@]}" --version`)
		},
		"scan": func(step map[string]any, _ string) bool {
			uses, _ := step["uses"].(string)
			with, _ := step["with"].(map[string]any)
			return strings.HasPrefix(uses, "anchore/scan-action@") && with["image"] == "mcp-registry:rc"
		},
		"edition check": func(step map[string]any, run string) bool {
			env, _ := step["env"].(map[string]any)
			return env["EDITION"] == "${{ matrix.image }}" && strings.Contains(run, "docker run --rm mcp-registry:rc")
		},
		"quick start smoke": func(_ map[string]any, run string) bool {
			return strings.Contains(run, "QUICKSTART_IMAGE=mcp-registry:rc") && strings.Contains(run, "bash scripts/quickstart-smoke.sh")
		},
		"compose smoke": func(step map[string]any, run string) bool {
			env, _ := step["env"].(map[string]any)
			return env["SMOKE_EDITION"] == "${{ matrix.image }}" && strings.Contains(run, "SMOKE_IMAGE=mcp-registry:rc") &&
				strings.Contains(run, "bash scripts/smoke.sh")
		},
	}
	for _, what := range sortedKeys(checks) {
		found := false
		for _, step := range stepsOf(test) {
			run, _ := step["run"].(string)
			if !checks[what](step, run) {
				continue
			}
			found = true
			if cond, ok := step["if"]; ok {
				add("job test runs its %s only if %v: every leg must run it", what, cond)
			}
		}
		if !found {
			add("job test has no %s of its leg's image", what)
		}
	}
	return problems
}

func TestBothImagesAreTestedBeforePublishing(t *testing.T) {
	if problems := bothImagesProblems(releaseJobs(t)); len(problems) > 0 {
		t.Errorf("%s:\n  %s", releaseWorkflowPath, strings.Join(problems, "\n  "))
	}
}

// dockerStages splits the Dockerfile into its stages by name, in order, with the stages and build
// contexts each one reads (FROM <stage>, COPY --from=<stage>, RUN --mount=...,from=<stage>).
type dockerStage struct {
	name string
	text string
	deps []string
}

var (
	fromLine  = regexp.MustCompile(`(?m)^FROM\s+(?:--platform=\S+\s+)?(\S+)(?:\s+AS\s+(\S+))?\s*$`)
	fromStage = regexp.MustCompile(`--from=([A-Za-z0-9_.-]+)|from=([A-Za-z0-9_.-]+)`)
)

func dockerStages(src string) []dockerStage {
	locs := fromLine.FindAllStringSubmatchIndex(src, -1)
	stages := make([]dockerStage, 0, len(locs))
	for i, loc := range locs {
		end := len(src)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		st := dockerStage{text: src[loc[0]:end]}
		if loc[4] >= 0 {
			st.name = src[loc[4]:loc[5]]
		}
		st.deps = append(st.deps, src[loc[2]:loc[3]])
		for _, m := range fromStage.FindAllStringSubmatch(st.text, -1) {
			st.deps = append(st.deps, m[1]+m[2])
		}
		stages = append(stages, st)
	}
	return stages
}

// copiesEE: a COPY of ee/ (or of anything under it) from the build context.
var copiesEE = regexp.MustCompile(`(?m)^COPY[ \t]+(?:\S+[ \t]+)*ee(?:/\S*)?[ \t]`)

// copiesWholeContext reports whether a stage copies the whole build context (COPY or ADD with `.`
// or `./` among its sources and no --from), which brings ee/ along: .dockerignore keeps ee/ in the
// context for go-build-ee. It reads the shell form on one line only: the JSON exec form
// (COPY [".", "/src"]) and sources on a continued line are not seen, a guard for this repository's
// own Dockerfile, not a Dockerfile parser.
func copiesWholeContext(stage string) bool {
	for _, line := range strings.Split(stage, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || (fields[0] != "COPY" && fields[0] != "ADD") {
			continue
		}
		var args []string
		fromStage := false
		for _, f := range fields[1:] {
			if strings.HasPrefix(f, "--") {
				fromStage = fromStage || strings.HasPrefix(f, "--from=")
				continue
			}
			args = append(args, f)
		}
		if fromStage || len(args) < 2 {
			continue
		}
		for _, src := range args[:len(args)-1] {
			if src == "." || src == "./" {
				return true
			}
		}
	}
	return false
}

// coreImageProblems: the last stage (the default target) is runtime; neither it nor any stage it
// reads copies ee/ (or the whole build context) or reads an enterprise stage (a name ending in -ee).
func coreImageProblems(dockerfile string) []string {
	var problems []string
	stages := dockerStages(dockerfile)
	byName := map[string]dockerStage{}
	for _, st := range stages {
		byName[st.name] = st
	}
	if len(stages) == 0 || stages[len(stages)-1].name != "runtime" {
		return []string{"the Dockerfile's last stage (the default target) is not runtime"}
	}
	seen := map[string]bool{}
	var walk func(name string)
	walk = func(name string) {
		st, ok := byName[name]
		if !ok || seen[name] {
			return
		}
		seen[name] = true
		if strings.HasSuffix(name, "-ee") {
			problems = append(problems, fmt.Sprintf("the core image (runtime) reads the enterprise stage %s", name))
		}
		if copiesEE.MatchString(st.text) {
			problems = append(problems, fmt.Sprintf("the core image (runtime) reads stage %s, which copies ee/", name))
		}
		if copiesWholeContext(st.text) {
			problems = append(problems, fmt.Sprintf("the core image (runtime) reads stage %s, which copies the whole build context (ee/ included)", name))
		}
		for _, dep := range st.deps {
			walk(dep)
		}
	}
	walk("runtime")
	return problems
}

// smokeEditionProblems: scripts/smoke.sh judges the edition of the image it runs (SMOKE_EDITION):
// `license` is an unknown command (exit 2) in the core and exit 0 in the enterprise edition.
func smokeEditionProblems(script string) []string {
	var problems []string
	for _, want := range []string{
		`EDITION="${SMOKE_EDITION:-core}"`,
		`core) want_license=2`,
		`ee) want_license=0`,
		`cli license`,
	} {
		if !strings.Contains(script, want) {
			problems = append(problems, fmt.Sprintf("scripts/smoke.sh does not contain %q (the edition's `license` exit code)", want))
		}
	}
	return problems
}

func TestCopiesWholeContextSeesOnlyTheContextAsASource(t *testing.T) {
	for line, want := range map[string]bool{
		"COPY . .":                      true,
		"COPY ./ /src":                  true,
		"COPY --chown=1000:1000 . /app": true,
		"ADD . /src":                    true,
		"COPY go.mod . /src/":           true,
		"COPY tsconfig.base.json ./":    false,
		"COPY --from=build . /out":      false,
		"COPY internal internal":        false,
		"COPY .dockerignore /x":         false,
		"RUN cp . /x":                   false,
	} {
		if got := copiesWholeContext("FROM x AS y\n" + line + "\n"); got != want {
			t.Errorf("%q: %v, want %v", line, got, want)
		}
	}
}

// The core image is built from no enterprise source, and every leg proves its edition: the compose
// smoke runs `mcp-registry license` (exit 2 in the core, 0 in -ee) and the edition check looks at
// the binary, the licence files and the label.
func TestTheCoreImageHasNoEE(t *testing.T) {
	raw, err := os.ReadFile("../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	problems := coreImageProblems(string(raw))
	smoke, err := os.ReadFile("../scripts/smoke.sh")
	if err != nil {
		t.Fatal(err)
	}
	problems = append(problems, smokeEditionProblems(string(smoke))...)
	if len(problems) > 0 {
		t.Errorf("%s", strings.Join(problems, "\n"))
	}
	// The check itself: a core runtime that takes the enterprise binary, or a stage of it that copies
	// ee/, or a runtime that is not the last stage, is refused.
	for name, broken := range map[string]string{
		"enterprise binary": strings.Replace(string(raw), "COPY --from=go-build /out/mcp-registry /usr/local/bin/mcp-registry",
			"COPY --from=go-build-ee /out/mcp-registry-ee /usr/local/bin/mcp-registry", 1),
		"ee/ copied":                 strings.Replace(string(raw), "COPY internal internal", "COPY internal internal\nCOPY ee ee", 1),
		"whole context copied":       strings.Replace(string(raw), "COPY internal internal", "COPY . .", 1),
		"whole context copied as ./": strings.Replace(string(raw), "COPY internal internal", "COPY --chown=0:0 ./ /src/", 1),
		"whole context added":        strings.Replace(string(raw), "COPY internal internal", "ADD . /src", 1),
		"not last":                   string(raw) + "\nFROM runtime AS later\n",
	} {
		if broken == string(raw) || len(coreImageProblems(broken)) == 0 {
			t.Errorf("a Dockerfile whose core image has the %s was not refused", name)
		}
	}
}

// eeStageProblems: the runtime-ee stage carries the commercial licence label and ee/LICENSE.
func eeStageProblems(dockerfile string) []string {
	var problems []string
	var ee *dockerStage
	for _, st := range dockerStages(dockerfile) {
		if st.name == "runtime-ee" {
			ee = &st
		}
	}
	if ee == nil {
		return []string{"the Dockerfile has no stage runtime-ee"}
	}
	if !strings.Contains(ee.text, `org.opencontainers.image.licenses="LicenseRef-mcp-registry-ee AND MIT"`) {
		problems = append(problems, `stage runtime-ee does not set org.opencontainers.image.licenses="LicenseRef-mcp-registry-ee AND MIT"`)
	}
	if !strings.Contains(ee.text, "COPY ee/LICENSE /usr/share/licenses/mcp-registry/ee-LICENSE") {
		problems = append(problems, "stage runtime-ee does not ship ee/LICENSE as /usr/share/licenses/mcp-registry/ee-LICENSE")
	}
	return problems
}

// The enterprise image is labelled with its own licence and MIT, in the Dockerfile and in the label
// push-digest sets (the matrix's licence of the ee leg; the core leg keeps MIT).
func TestTheEEImageIsLabelledCommercial(t *testing.T) {
	raw, err := os.ReadFile("../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	problems := eeStageProblems(string(raw))
	jobs := releaseJobs(t)
	digest, _ := jobs["push-digest"].(map[string]any)
	problems = append(problems, licenceLabelProblems(digest)...)
	if len(problems) > 0 {
		t.Errorf("%s", strings.Join(problems, "\n"))
	}
}
