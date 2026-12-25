//go:build compat

package compat_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// The Helm chart (deploy/helm/mcp-registry), judged Docker-free and without helm, from its files
// (run by make go-verify by name; make helm-lint and scripts/helm-smoke.sh run the real helm):
//   - Chart.yaml's version and appVersion equal the VERSION file;
//   - the startupProbe and the livenessProbe ask /livez, the readinessProbe /readyz, and the
//     startupProbe gives the process at least 180 seconds (the port opens only after the migrations
//     and the model load, which may take 2 minutes; a livenessProbe alone would restart it in a loop);
//   - the pod runs as uid and gid 1000, non-root, seccomp RuntimeDefault, with a read-only root
//     filesystem, no privilege escalation and every capability dropped;
//   - the secrets key, the database password, the OIDC client secret and the enterprise licence key
//     reach the app only as files of the mounted existingSecret (SECRETS_KEY_FILE, PGPASSWORD_FILE,
//     OIDC_CLIENT_SECRET_FILE, LICENSE_KEY_FILE), and so do the audit export's chain keys, webhook
//     secrets and syslog CA (AUDIT_CHAIN_KEY_FILE, AUDIT_CHAIN_KEY_PREVIOUS_FILE,
//     AUDIT_WEBHOOK_SECRET_FILE, AUDIT_WEBHOOK_AUTHORIZATION_FILE, AUDIT_SYSLOG_CA_FILE): no
//     template takes a value from a Secret into the environment, and the values schema refuses those
//     variables in `env`;
//   - one replica unless cluster.enabled (TestTheChartsClusterValues; the rendered cluster is judged by
//     scripts/helm-smoke.sh --lint, which has helm), rolled out one at a time without taking the old pod away first (maxSurge 1,
//     maxUnavailable 0); a preStop pause before SIGTERM (the Service drops a terminating pod
//     concurrently, and the server closes its listener within 2 s) and a grace period that covers the
//     pause and the server's 10 s.
//
// A template is read as YAML after its template actions are dropped: a line that is only actions
// goes, an action inside a line becomes the word TEMPLATED. The chart keeps every action that
// shapes these checks on a line of its own, so the skeleton parses and the literal values stay.

const (
	chartDir      = "../deploy/helm/mcp-registry"
	chartMountDir = "/run/secrets/mcp-registry"
	// minStartupSeconds is what the startupProbe must allow before the livenessProbe takes over.
	minStartupSeconds = 180
)

var (
	templateAction  = regexp.MustCompile(`\{\{.*?\}\}`)
	templateComment = regexp.MustCompile(`(?s)\{\{-?\s*/\*.*?\*/\s*-?\}\}`)
)

// templateSkeleton drops the template actions of a chart template (see above).
func templateSkeleton(src string) string {
	var out []string
	for _, line := range strings.Split(templateComment.ReplaceAllString(src, ""), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && templateAction.ReplaceAllString(trimmed, "") == "" {
			continue
		}
		out = append(out, templateAction.ReplaceAllString(line, "TEMPLATED"))
	}
	return strings.Join(out, "\n")
}

func readChartFile(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(chartDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// path walks a decoded YAML document by map keys and list indexes.
func yamlAt(v any, keys ...any) any {
	for _, k := range keys {
		switch k := k.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[k]
		case int:
			l, _ := v.([]any)
			if k >= len(l) {
				return nil
			}
			v = l[k]
		}
	}
	return v
}

// deploymentSkeleton parses the skeleton of the Deployment template; problems if it does not parse.
func deploymentSkeleton(src string) (map[string]any, []string) {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(templateSkeleton(src)), &doc); err != nil {
		return nil, []string{"templates/deployment.yaml does not parse once its template actions are dropped: " + err.Error()}
	}
	if doc["kind"] != "Deployment" {
		return nil, []string{fmt.Sprintf("templates/deployment.yaml is a %v, want a Deployment", doc["kind"])}
	}
	return doc, nil
}

// appContainer is the one container of the pod; problems if there is not exactly one.
func appContainer(doc map[string]any) (map[string]any, []string) {
	containers, _ := yamlAt(doc, "spec", "template", "spec", "containers").([]any)
	if len(containers) != 1 {
		return nil, []string{fmt.Sprintf("the pod has %d containers, want exactly the app", len(containers))}
	}
	c, _ := containers[0].(map[string]any)
	return c, nil
}

func asInt(v any) (int, bool) {
	n, ok := v.(int)
	return n, ok
}

// probeProblems: startup and liveness on /livez, readiness on /readyz, all on the http port, and
// the startupProbe allows at least minStartupSeconds.
func probeProblems(src string) []string {
	doc, problems := deploymentSkeleton(src)
	if doc == nil {
		return problems
	}
	c, problems := appContainer(doc)
	if c == nil {
		return problems
	}
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	for probe, want := range map[string]string{"startupProbe": "/livez", "livenessProbe": "/livez", "readinessProbe": "/readyz"} {
		p, _ := c[probe].(map[string]any)
		if p == nil {
			add("the container has no %s", probe)
			continue
		}
		if got := yamlAt(p, "httpGet", "path"); got != want {
			add("the %s asks %v, want %s", probe, got, want)
		}
		if got := yamlAt(p, "httpGet", "port"); got != "http" {
			add("the %s asks port %v, want http (3000)", probe, got)
		}
	}
	startup, _ := c["startupProbe"].(map[string]any)
	period, okPeriod := asInt(startup["periodSeconds"])
	failures, okFailures := asInt(startup["failureThreshold"])
	delay, _ := asInt(startup["initialDelaySeconds"])
	if !okPeriod || !okFailures || delay+period*failures < minStartupSeconds {
		add("the startupProbe allows %v + %v x %v seconds, want at least %d (migrations and the model load come before the port opens)",
			startup["initialDelaySeconds"], startup["periodSeconds"], startup["failureThreshold"], minStartupSeconds)
	}
	return problems
}

// securityProblems: the pod and its container run as uid/gid 1000, read-only, without privileges.
func securityProblems(src string) []string {
	doc, problems := deploymentSkeleton(src)
	if doc == nil {
		return problems
	}
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	pod, _ := yamlAt(doc, "spec", "template", "spec", "securityContext").(map[string]any)
	for key, want := range map[string]any{"runAsNonRoot": true, "runAsUser": 1000, "runAsGroup": 1000, "fsGroup": 1000} {
		if pod[key] != want {
			add("the pod's securityContext has %s: %v, want %v", key, pod[key], want)
		}
	}
	if got := yamlAt(pod, "seccompProfile", "type"); got != "RuntimeDefault" {
		add("the pod's seccompProfile is %v, want RuntimeDefault", got)
	}
	c, more := appContainer(doc)
	if c == nil {
		return append(problems, more...)
	}
	sc, _ := c["securityContext"].(map[string]any)
	for key, want := range map[string]any{"readOnlyRootFilesystem": true, "allowPrivilegeEscalation": false} {
		if sc[key] != want {
			add("the container's securityContext has %s: %v, want %v", key, sc[key], want)
		}
	}
	if _, ok := sc["privileged"]; ok && sc["privileged"] != false {
		add("the container is privileged: %v", sc["privileged"])
	}
	drop, _ := yamlAt(sc, "capabilities", "drop").([]any)
	if len(drop) != 1 || drop[0] != "ALL" {
		add("the container drops the capabilities %v, want [ALL]", drop)
	}
	if caps, _ := yamlAt(sc, "capabilities").(map[string]any); caps["add"] != nil {
		add("the container adds capabilities %v", caps["add"])
	}
	// preStop pauses before SIGTERM (the endpoints drop the pod meanwhile), then the server takes
	// at most 10 s: the grace period covers both with 5 s to spare.
	pause := yamlAt(c, "lifecycle", "preStop", "exec", "command")
	cmd, _ := pause.([]any)
	pauseSeconds := 0
	if len(cmd) == 2 && cmd[0] == "sleep" {
		_, _ = fmt.Sscan(fmt.Sprint(cmd[1]), &pauseSeconds)
	}
	if pauseSeconds < 3 {
		add("the container's preStop is %v, want [sleep N] with N >= 3 (the Service drops a terminating pod concurrently with SIGTERM, and the server closes its listener within 2 s)", pause)
	}
	grace, _ := asInt(yamlAt(doc, "spec", "template", "spec", "terminationGracePeriodSeconds"))
	if grace < pauseSeconds+15 {
		add("terminationGracePeriodSeconds is %d, want at least the preStop pause (%d s) + 15 (the server stops within 10 s)", grace, pauseSeconds)
	}
	if got, _ := asInt(yamlAt(doc, "spec", "replicas")); got != 1 {
		add("the Deployment runs %v replicas, want exactly 1 (several replicas only through cluster.enabled, printed by an action)", yamlAt(doc, "spec", "replicas"))
	}
	if got := yamlAt(doc, "spec", "template", "spec", "automountServiceAccountToken"); got != false {
		add("the pod mounts its service account token (automountServiceAccountToken: %v): the gateway never talks to the Kubernetes API", got)
	}
	return problems
}

// fileVariables are the variables whose value is a file of the mounted existingSecret, by its key.
var fileVariables = map[string]string{ //nolint:gosec // G101: variable names and Secret key names, not credentials
	"SECRETS_KEY_FILE":        "secrets-key",
	"SECRETS_KEY_OLD_FILE":    "secrets-key-old",
	"PGPASSWORD_FILE":         "pg-password",
	"OIDC_CLIENT_SECRET_FILE": "oidc-client-secret",
	"LICENSE_KEY_FILE":        "license-key",
	// The enterprise image's audit export (auditExport.*).
	"AUDIT_CHAIN_KEY_FILE":             "audit-chain-key",
	"AUDIT_CHAIN_KEY_PREVIOUS_FILE":    "audit-chain-key-previous",
	"AUDIT_WEBHOOK_SECRET_FILE":        "audit-webhook-secret",
	"AUDIT_WEBHOOK_AUTHORIZATION_FILE": "audit-webhook-authorization",
	"AUDIT_SYSLOG_CA_FILE":             "audit-syslog-ca",
	// The credential of the trace receiver (tracing.headers).
	"OTEL_EXPORTER_OTLP_HEADERS_FILE": "otlp-headers",
}

// secretVariables never appear in the environment the chart builds, nor in the values' `env`.
var secretVariables = []string{
	"SECRETS_KEY", "SECRETS_KEY_OLD", "PGPASSWORD", "OIDC_CLIENT_SECRET", "LICENSE_KEY",
	"AUDIT_CHAIN_KEY", "AUDIT_CHAIN_KEY_PREVIOUS", "AUDIT_WEBHOOK_SECRET", "AUDIT_WEBHOOK_AUTHORIZATION",
	"OTEL_EXPORTER_OTLP_HEADERS", "OTEL_EXPORTER_OTLP_TRACES_HEADERS",
}

// secretFileProblems: the secrets reach the app only as files of the mounted existingSecret.
func secretFileProblems(deployment string, others map[string]string) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	all := map[string]string{"deployment.yaml": deployment}
	for name, src := range others {
		all[name] = src
	}
	for _, name := range sortedKeys(all) {
		for _, banned := range []string{"secretKeyRef", "envFrom"} {
			if strings.Contains(all[name], banned) {
				add("templates/%s uses %s: secrets reach the app only as files of the mounted existingSecret", name, banned)
			}
		}
	}
	doc, more := deploymentSkeleton(deployment)
	if doc == nil {
		return append(problems, more...)
	}
	c, more := appContainer(doc)
	if c == nil {
		return append(problems, more...)
	}
	env := map[string]any{}
	envList, _ := yamlAt(c, "env").([]any)
	for _, e := range envList {
		name, _ := yamlAt(e, "name").(string)
		if yamlAt(e, "valueFrom") != nil {
			add("the variable %s takes its value from %v: give it a plain value or a file", name, yamlAt(e, "valueFrom"))
		}
		env[name] = yamlAt(e, "value")
	}
	for _, name := range secretVariables {
		if _, ok := env[name]; ok {
			add("the environment sets %s: the chart passes it only as %s_FILE", name, name)
		}
	}
	for _, name := range sortedKeys(fileVariables) {
		want := chartMountDir + "/" + fileVariables[name]
		if env[name] != want {
			add("the environment sets %s to %v, want %s", name, env[name], want)
		}
	}
	mounted := false
	mounts, _ := yamlAt(c, "volumeMounts").([]any)
	volumes, _ := yamlAt(doc, "spec", "template", "spec", "volumes").([]any)
	for _, m := range mounts {
		if yamlAt(m, "mountPath") == chartMountDir {
			mounted = yamlAt(m, "readOnly") == true
			volume := yamlAt(m, "name")
			for _, v := range volumes {
				if yamlAt(v, "name") == volume && yamlAt(v, "secret", "secretName") == nil {
					add("the volume mounted at %s is not a Secret", chartMountDir)
				}
			}
		}
	}
	if !mounted {
		add("the existingSecret is not mounted read-only at %s", chartMountDir)
	}
	return problems
}

func chartTemplates(t *testing.T) (string, map[string]string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(chartDir, "templates", "*"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no chart templates (%v)", err)
	}
	others := map[string]string{}
	deployment := ""
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(f) == "deployment.yaml" {
			deployment = string(raw)
		} else {
			others[filepath.Base(f)] = string(raw)
		}
	}
	if deployment == "" {
		t.Fatal("the chart has no templates/deployment.yaml")
	}
	return deployment, others
}

func TestTheChartFollowsVERSION(t *testing.T) {
	raw, err := os.ReadFile("../VERSION")
	if err != nil {
		t.Fatal(err)
	}
	version := strings.TrimSpace(string(raw))
	var chart map[string]any
	if err := yaml.Unmarshal([]byte(readChartFile(t, "Chart.yaml")), &chart); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"version", "appVersion"} {
		if got := fmt.Sprint(chart[key]); got != version {
			t.Errorf("Chart.yaml %s is %q, want the VERSION file's %q", key, got, version)
		}
	}
	if chart["apiVersion"] != "v2" || chart["name"] != "mcp-registry" {
		t.Errorf("Chart.yaml is apiVersion %v, name %v; want v2, mcp-registry", chart["apiVersion"], chart["name"])
	}
	if deps, ok := chart["dependencies"]; ok {
		t.Errorf("Chart.yaml has dependencies %v: the database is external, the chart has none", deps)
	}
}

func TestTheChartProbesTheRightPaths(t *testing.T) {
	deployment, _ := chartTemplates(t)
	if problems := probeProblems(deployment); len(problems) > 0 {
		t.Errorf("templates/deployment.yaml:\n  %s", strings.Join(problems, "\n  "))
	}
}

func TestTheChartRunsReadOnlyAsUser1000(t *testing.T) {
	deployment, _ := chartTemplates(t)
	if problems := securityProblems(deployment); len(problems) > 0 {
		t.Errorf("templates/deployment.yaml:\n  %s", strings.Join(problems, "\n  "))
	}
}

func TestTheChartPassesSecretsOnlyAsFiles(t *testing.T) {
	deployment, others := chartTemplates(t)
	if problems := secretFileProblems(deployment, others); len(problems) > 0 {
		t.Errorf("the chart's templates:\n  %s", strings.Join(problems, "\n  "))
	}
	// The values schema refuses the secret variables (and the ones the chart owns) in `env`.
	var schema map[string]any
	if err := json.Unmarshal([]byte(readChartFile(t, "values.schema.json")), &schema); err != nil {
		t.Fatal(err)
	}
	refused, _ := yamlAt(schema, "properties", "env", "propertyNames", "not", "enum").([]any)
	for _, name := range append(append(slices.Clone(secretVariables), sortedKeys(fileVariables)...), "PUBLIC_URL", "DATABASE_URL", "DATABASE_MIGRATION_URL", "PORT", "METRICS_PORT", "EXPECT_EDITION", "CLUSTER_MODE") {
		if !slices.Contains(refused, any(name)) {
			t.Errorf("values.schema.json does not refuse %s in env (properties.env.propertyNames.not.enum is %v)", name, refused)
		}
	}
}

func TestTheChartRequiresPublicURLAndExistingSecret(t *testing.T) {
	var schema map[string]any
	if err := json.Unmarshal([]byte(readChartFile(t, "values.schema.json")), &schema); err != nil {
		t.Fatal(err)
	}
	required, _ := schema["required"].([]any)
	for _, key := range []string{"publicUrl", "existingSecret", "database"} {
		if !slices.Contains(required, any(key)) {
			t.Errorf("values.schema.json does not require %s (required: %v)", key, required)
		}
	}
	for _, key := range []string{"publicUrl", "existingSecret"} {
		if n, _ := yamlAt(schema, "properties", key, "minLength").(float64); n < 1 {
			t.Errorf("values.schema.json accepts an empty %s (minLength %v)", key, yamlAt(schema, "properties", key, "minLength"))
		}
	}
	if _, ok := yamlAt(schema, "properties", "replicaCount").(map[string]any); ok {
		t.Error("values.schema.json offers replicaCount: several replicas are cluster.replicas")
	}
}

func TestTheChartRollsOutWithoutDowntime(t *testing.T) {
	var values map[string]any
	if err := yaml.Unmarshal([]byte(readChartFile(t, "values.yaml")), &values); err != nil {
		t.Fatal(err)
	}
	if _, ok := values["replicaCount"]; ok {
		t.Error("values.yaml offers replicaCount: several replicas are cluster.replicas")
	}
	strategy := values["strategy"]
	if yamlAt(strategy, "type") != "RollingUpdate" || yamlAt(strategy, "rollingUpdate", "maxSurge") != 1 || yamlAt(strategy, "rollingUpdate", "maxUnavailable") != 0 {
		t.Errorf("values.yaml strategy is %v, want RollingUpdate with maxSurge 1 and maxUnavailable 0", strategy)
	}
	deployment, _ := chartTemplates(t)
	if !strings.Contains(deployment, "toYaml .Values.strategy") {
		t.Error("templates/deployment.yaml does not take its strategy from .Values.strategy")
	}
}

// The cluster is off by default, no value moves an install to the enterprise image by itself, and the
// schema ties cluster.enabled to the edition, the licence and a rollout that keeps every replica.
func TestTheChartsClusterValues(t *testing.T) {
	var values, schema map[string]any
	if err := yaml.Unmarshal([]byte(readChartFile(t, "values.yaml")), &values); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(readChartFile(t, "values.schema.json")), &schema); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path []any
		want any
	}{
		{[]any{"edition"}, "core"},
		{[]any{"image", "repository"}, ""},
		{[]any{"cluster", "enabled"}, false},
		{[]any{"cluster", "replicas"}, 2},
		{[]any{"cluster", "autoscaling", "enabled"}, false},
		{[]any{"cluster", "podDisruptionBudget", "maxUnavailable"}, 1},
		{[]any{"networkPolicy", "enabled"}, false},
		{[]any{"secretsKeyOld"}, false},
	} {
		if got := yamlAt(values, c.path...); got != c.want {
			t.Errorf("values.yaml %v is %v, want %v", c.path, got, c.want)
		}
	}
	cluster := yamlAt(schema, "allOf", 0)
	if yamlAt(cluster, "if", "properties", "cluster", "properties", "enabled", "const") != true {
		t.Fatalf("the first rule of the schema's allOf is not about cluster.enabled: %v", cluster)
	}
	then := []any{"then", "properties"}
	for _, c := range []struct {
		path []any
		want any
	}{
		{[]any{"edition", "const"}, "ee"},
		{[]any{"license", "properties", "enabled", "const"}, true},
		{[]any{"strategy", "properties", "type", "const"}, "RollingUpdate"},
		{[]any{"strategy", "properties", "rollingUpdate", "properties", "maxUnavailable", "enum", 0}, 0.0},
	} {
		if got := yamlAt(cluster, append(slices.Clone(then), c.path...)...); got != c.want {
			t.Errorf("with cluster.enabled the schema's %v is %v, want %v", c.path, got, c.want)
		}
	}
	if got, _ := yamlAt(schema, "properties", "cluster", "properties", "replicas", "minimum").(float64); got != 2 {
		t.Errorf("cluster.replicas has the minimum %v, want 2", got)
	}
}

// The workflows install the helm the smoke script pins (one version for lint, smoke and release).
func TestTheWorkflowsInstallThePinnedHelm(t *testing.T) {
	raw, err := os.ReadFile("../scripts/helm-smoke.sh")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^HELM_VERSION=(v\d+\.\d+\.\d+)$`).FindStringSubmatch(string(raw))
	if m == nil {
		t.Fatal("scripts/helm-smoke.sh pins no HELM_VERSION=vX.Y.Z")
	}
	jobs := releaseJobs(t)
	installs := 0
	for _, name := range sortedKeys(jobs) {
		job, _ := jobs[name].(map[string]any)
		for _, step := range stepsOf(job) {
			uses, _ := step["uses"].(string)
			if !strings.HasPrefix(uses, "azure/setup-helm@") {
				continue
			}
			installs++
			if got := yamlAt(step, "with", "version"); got != m[1] {
				t.Errorf("job %s installs helm %v, want the version scripts/helm-smoke.sh pins (%s)", name, got, m[1])
			}
			if got := yamlAt(step, "with", "checksum-policy"); got != "required" {
				t.Errorf("job %s installs helm with checksum-policy %v, want required", name, got)
			}
		}
	}
	if installs == 0 {
		t.Error("release.yml installs no helm")
	}
}

// Each mutation of the real Deployment template must be refused with a reason naming what changed;
// a mutation whose text is not found exactly once fails, so none silently stops mutating.
func TestHelmChartGuardRefusesBrokenCopies(t *testing.T) {
	deployment, others := chartTemplates(t)
	all := func(src string) []string {
		problems := probeProblems(src)
		problems = append(problems, securityProblems(src)...)
		return append(problems, secretFileProblems(src, others)...)
	}
	if problems := all(deployment); len(problems) > 0 {
		t.Fatalf("the real template is refused: %q", problems)
	}
	cases := []struct{ name, old, new, reason string }{
		{"liveness asks /readyz", "          livenessProbe:\n            httpGet:\n              path: /livez\n", "          livenessProbe:\n            httpGet:\n              path: /readyz\n", "the livenessProbe asks /readyz"},
		{"readiness asks /livez", "          readinessProbe:\n            httpGet:\n              path: /readyz\n", "          readinessProbe:\n            httpGet:\n              path: /livez\n", "the readinessProbe asks /livez"},
		{"no startupProbe", "          startupProbe:\n", "          startupProbeGone:\n", "the container has no startupProbe"},
		{"a short startup", "            failureThreshold: 36\n", "            failureThreshold: 6\n", "the startupProbe allows"},
		{"writable root filesystem", "readOnlyRootFilesystem: true", "readOnlyRootFilesystem: false", "readOnlyRootFilesystem: false"},
		{"privilege escalation", "allowPrivilegeEscalation: false", "allowPrivilegeEscalation: true", "allowPrivilegeEscalation: true"},
		{"root user", "runAsUser: 1000", "runAsUser: 0", "runAsUser: 0"},
		{"capabilities kept", "              drop: [ALL]\n", "              drop: [NET_RAW]\n", "drops the capabilities [NET_RAW]"},
		{"no seccomp", "          type: RuntimeDefault\n", "          type: Unconfined\n", "seccompProfile is Unconfined"},
		{"two replicas", "  replicas: 1\n", "  replicas: 2\n", "runs 2 replicas"},
		{"short grace", "terminationGracePeriodSeconds: 20", "terminationGracePeriodSeconds: 15", "terminationGracePeriodSeconds is 15"},
		{"no pause before SIGTERM", "                command: [sleep, '5']\n", "                command: [mcp-registry, --version]\n", "the container's preStop is"},
		{"the key from the environment", "            - name: SECRETS_KEY_FILE\n              value: /run/secrets/mcp-registry/secrets-key\n", "            - name: SECRETS_KEY\n              valueFrom:\n                secretKeyRef:\n                  name: x\n                  key: secrets-key\n", "uses secretKeyRef"},
		{"the password file elsewhere", "value: /run/secrets/mcp-registry/pg-password", "value: /tmp/pg-password", "PGPASSWORD_FILE to /tmp/pg-password"},
		{"the licence key from the environment", "            - name: LICENSE_KEY_FILE\n              value: /run/secrets/mcp-registry/license-key\n", "            - name: LICENSE_KEY\n              value: TEMPLATED\n", "the environment sets LICENSE_KEY"},
		{"the chain key from the environment", "            - name: AUDIT_CHAIN_KEY_FILE\n              value: /run/secrets/mcp-registry/audit-chain-key\n", "            - name: AUDIT_CHAIN_KEY\n              value: TEMPLATED\n", "the environment sets AUDIT_CHAIN_KEY"},
		{"the webhook secret file elsewhere", "value: /run/secrets/mcp-registry/audit-webhook-secret", "value: /tmp/audit-webhook-secret", "AUDIT_WEBHOOK_SECRET_FILE to /tmp/audit-webhook-secret"},
		{"the secret mounted writable", "              readOnly: true\n", "              readOnly: false\n", "not mounted read-only"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if n := strings.Count(deployment, c.old); n != 1 {
				t.Fatalf("the text to mutate occurs %d times in templates/deployment.yaml, want once: %q", n, c.old)
			}
			problems := all(strings.Replace(deployment, c.old, c.new, 1))
			if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, c.reason) }) {
				t.Errorf("the broken copy was not refused for %q; problems: %q", c.reason, problems)
			}
		})
	}
}

// scripts/check-release-version.mjs refuses a chart whose version or appVersion is not the VERSION
// file's, for a tag and in a rehearsal alike (run on a copy of the script in a temporary tree).
func TestReleaseVersionCheckFollowsTheChart(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed (the release workflow runs the script with Node 22)")
	}
	script, err := os.ReadFile("../scripts/check-release-version.mjs")
	if err != nil {
		t.Fatal(err)
	}
	run := func(t *testing.T, version, appVersion, arg string) (string, int) {
		t.Helper()
		root := t.TempDir()
		files := map[string]string{
			"scripts/check-release-version.mjs": string(script),
			"VERSION":                           "2.3.0\n",
			"CHANGELOG.md":                      "# Changelog\n\n## [2.3.0] - 2026-12-05\n",
			"deploy/helm/mcp-registry/Chart.yaml": "apiVersion: v2\nname: mcp-registry\nversion: " + version +
				"\nappVersion: \"" + appVersion + "\"\n",
		}
		for name, content := range files {
			if err := os.MkdirAll(filepath.Join(root, filepath.Dir(name)), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		out, err := exec.Command(node, filepath.Join(root, "scripts/check-release-version.mjs"), arg).CombinedOutput()
		code := 0
		if exitErr, ok := err.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return string(out), code
	}
	for _, arg := range []string{"v2.3.0", "--rehearsal"} {
		if out, code := run(t, "2.3.0", "2.3.0", arg); code != 0 {
			t.Errorf("%s with the chart at 2.3.0: exit %d, want 0 (%s)", arg, code, out)
		}
		if out, code := run(t, "2.2.1", "2.3.0", arg); code != 1 || !strings.Contains(out, "Chart.yaml version is 2.2.1") {
			t.Errorf("%s with the chart's version 2.2.1: exit %d (%s), want 1 naming the chart's version", arg, code, out)
		}
		if out, code := run(t, "2.3.0", "2.2.1", arg); code != 1 || !strings.Contains(out, "Chart.yaml appVersion is 2.2.1") {
			t.Errorf("%s with the chart's appVersion 2.2.1: exit %d (%s), want 1 naming the chart's appVersion", arg, code, out)
		}
	}
}
