{{/* The release's full name: the release name, or <release>-mcp-registry when it lacks the chart's name. */}}
{{- define "mcp-registry.fullname" -}}
{{- if contains .Chart.Name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name .Chart.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "mcp-registry.selectorLabels" -}}
app.kubernetes.io/name: {{ .Chart.Name }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "mcp-registry.labels" -}}
{{ include "mcp-registry.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end -}}

{{- define "mcp-registry.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "mcp-registry.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{/*
The edition, `core` or `ee`. `edition` and the other values added after 3.0 are read so that a release
upgraded with --reuse-values, whose stored values lack them, renders as before.
*/}}
{{- define "mcp-registry.edition" -}}
{{- default "core" .Values.edition -}}
{{- end -}}

{{/* Not empty when the cluster mode is on. */}}
{{- define "mcp-registry.clustered" -}}
{{- if (.Values.cluster).enabled -}}true{{- end -}}
{{- end -}}

{{/*
The image: repository@digest when a digest is set, else repository:tag (default the appVersion).
Without a repository the edition names the published one.
*/}}
{{- define "mcp-registry.image" -}}
{{- $published := "ghcr.io/ai-pipes/mcp-registry" -}}
{{- if eq (include "mcp-registry.edition" .) "ee" -}}{{- $published = "ghcr.io/ai-pipes/mcp-registry-ee" -}}{{- end -}}
{{- $repository := default $published .Values.image.repository -}}
{{- if .Values.image.digest -}}
{{- printf "%s@%s" $repository .Values.image.digest -}}
{{- else -}}
{{- printf "%s:%s" $repository (default .Chart.AppVersion .Values.image.tag) -}}
{{- end -}}
{{- end -}}

{{/*
What the chart refuses to install. values.schema.json refuses the same; this repeats it with a reason
in words, and for a helm run that skips the schema.
*/}}
{{- define "mcp-registry.validate" -}}
{{- if and .Values.database.migrationUrl (regexMatch "^[^/]*//[^/@]*:[^/@]*@|[?&]password=" .Values.database.migrationUrl) -}}
{{- fail "database.migrationUrl must not carry a password: it is the existingSecret's key pg-password, as for database.url" -}}
{{- end -}}
{{- if include "mcp-registry.clustered" . -}}
{{- $c := .Values.cluster -}}
{{- if ne (include "mcp-registry.edition" .) "ee" -}}
{{- fail "cluster.enabled needs edition: ee (several replicas from this chart are a feature of the enterprise edition; OPERATIONS.md, \"Running several replicas\", describes your own manifests)" -}}
{{- end -}}
{{- if not .Values.license.enabled -}}
{{- fail "cluster.enabled needs license.enabled and the licence key as the existingSecret's key license-key" -}}
{{- end -}}
{{- if ne .Values.strategy.type "RollingUpdate" -}}
{{- fail "cluster.enabled needs strategy.type RollingUpdate: Recreate stops every replica at once" -}}
{{- end -}}
{{- if not (has (toString (dig "rollingUpdate" "maxUnavailable" 0 .Values.strategy)) (list "0" "0%")) -}}
{{- fail "cluster.enabled needs strategy.rollingUpdate.maxUnavailable 0: a new replica is ready before an old one stops" -}}
{{- end -}}
{{- if lt (int $c.replicas) 2 -}}
{{- fail "cluster.replicas must be at least 2" -}}
{{- end -}}
{{- with $c.autoscaling -}}
{{- if .enabled -}}
{{- if lt (int .minReplicas) 2 -}}
{{- fail "cluster.autoscaling.minReplicas must be at least 2" -}}
{{- end -}}
{{- if gt (int .minReplicas) (int .maxReplicas) -}}
{{- fail "cluster.autoscaling.minReplicas must not exceed maxReplicas" -}}
{{- end -}}
{{- if not (dig "requests" "cpu" "" $.Values.resources) -}}
{{- fail "cluster.autoscaling needs resources.requests.cpu: the target is a share of it" -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- else if ((.Values.cluster).autoscaling).enabled -}}
{{- fail "cluster.autoscaling.enabled needs cluster.enabled" -}}
{{- end -}}
{{- end -}}

{{/*
The topology spread constraints: the operator's, else in cluster mode a soft spread over nodes, counted
per revision so that a rollout does not lean on the old pods. Only the node: a second constraint for the
zone would switch both off on nodes without a zone label (the scheduler skips such nodes when it scores),
so the zone is in mcp-registry.affinity.
*/}}
{{- define "mcp-registry.topologySpread" -}}
{{- if .Values.topologySpreadConstraints -}}
{{- toYaml .Values.topologySpreadConstraints -}}
{{- else if include "mcp-registry.clustered" . -}}
- maxSkew: 1
  topologyKey: kubernetes.io/hostname
  whenUnsatisfiable: ScheduleAnyway
  matchLabelKeys: [pod-template-hash]
  labelSelector:
    matchLabels:
      {{- include "mcp-registry.selectorLabels" . | nindent 6 }}
{{- end -}}
{{- end -}}

{{/* The affinity: the operator's, else in cluster mode (with the chart's own spread) a preference for zones without a replica. */}}
{{- define "mcp-registry.affinity" -}}
{{- if .Values.affinity -}}
{{- toYaml .Values.affinity -}}
{{- else if and (include "mcp-registry.clustered" .) (not .Values.topologySpreadConstraints) -}}
podAntiAffinity:
  preferredDuringSchedulingIgnoredDuringExecution:
    - weight: 100
      podAffinityTerm:
        topologyKey: topology.kubernetes.io/zone
        labelSelector:
          matchLabels:
            {{- include "mcp-registry.selectorLabels" . | nindent 12 }}
{{- end -}}
{{- end -}}

{{/* The most replicas the release runs outside a rollout. */}}
{{- define "mcp-registry.maxReplicas" -}}
{{- if not (include "mcp-registry.clustered" .) -}}1
{{- else if .Values.cluster.autoscaling.enabled -}}{{ int .Values.cluster.autoscaling.maxReplicas }}
{{- else -}}{{ int .Values.cluster.replicas }}
{{- end -}}
{{- end -}}

{{/* The pods a rollout adds (strategy.rollingUpdate.maxSurge, a number or a share rounded up). */}}
{{- define "mcp-registry.surge" -}}
{{- $surge := toString (dig "rollingUpdate" "maxSurge" 1 .Values.strategy) -}}
{{- if hasSuffix "%" $surge -}}
{{- ceil (divf (mulf (float64 (include "mcp-registry.maxReplicas" .)) (float64 (trimSuffix "%" $surge))) 100) | int -}}
{{- else -}}{{ int $surge }}
{{- end -}}
{{- end -}}

{{/* The database connections one replica may open: DB_POOL_MAX, and 4 of the SCIM module. */}}
{{- define "mcp-registry.connectionsPerReplica" -}}
{{- $pool := int (default 10 .Values.env.DB_POOL_MAX) -}}
{{- if eq (toString .Values.env.SCIM) "on" -}}{{ add $pool 4 }}{{- else -}}{{ $pool }}{{- end -}}
{{- end -}}

{{/* The metrics listener's port (METRICS_PORT); fixed. */}}
{{- define "mcp-registry.metricsPort" -}}9464{{- end -}}
