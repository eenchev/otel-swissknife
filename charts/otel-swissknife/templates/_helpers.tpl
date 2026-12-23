{{- define "otel-swissknife.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
The name of the release objects. In the distributed mode each role adds
its name: <release>-otel-swissknife-main and so on.
*/}}
{{- define "otel-swissknife.fullname" -}}
{{- $base := include "otel-swissknife.baseName" . }}
{{- if .component }}
{{- printf "%s-%s" ($base | trunc (int (sub 62 (len .component)))) .component | trimSuffix "-" }}
{{- else }}
{{- $base }}
{{- end }}
{{- end }}

{{/* The name of the release, without the role. */}}
{{- define "otel-swissknife.baseName" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{- define "otel-swissknife.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "otel-swissknife.labels" -}}
helm.sh/chart: {{ include "otel-swissknife.chart" . }}
{{ include "otel-swissknife.selectorLabels" . }}
app.kubernetes.io/version: {{ .Values.image.tag | default .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{- define "otel-swissknife.selectorLabels" -}}
app.kubernetes.io/name: {{ include "otel-swissknife.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- with .component }}
app.kubernetes.io/component: {{ . }}
{{- end }}
{{- end }}

{{- define "otel-swissknife.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include (ternary "otel-swissknife.fullname" "otel-swissknife.baseName" (hasKey . "ownServiceAccount")) .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{- define "otel-swissknife.image" -}}
{{- if .Values.image.digest }}
{{- printf "%s@%s" .Values.image.repository .Values.image.digest }}
{{- else }}
{{- printf "%s:%s" .Values.image.repository (.Values.image.tag | default .Chart.AppVersion) }}
{{- end }}
{{- end }}

{{/*
The config.yaml that the chart writes: the config value, plus the listen
addresses of the Jaeger agent UDP receivers when jaeger.enabled is true (the
application has no flags for them). Empty when there is nothing to write.
*/}}
{{- define "otel-swissknife.config" -}}
{{- $c := deepCopy (.Values.config | default dict) }}
{{- if .Values.jaeger.enabled }}
{{- $r := get $c "receivers" | default dict }}
{{- range $kind, $port := dict "jaeger_compact" .Values.ports.jaegerCompact "jaeger_binary" .Values.ports.jaegerBinary }}
{{- $l := get $r $kind | default dict }}
{{- $_ := set $l "listen" (printf "0.0.0.0:%v" $port) }}
{{- $_ = set $r $kind $l }}
{{- end }}
{{- $_ := set $c "receivers" $r }}
{{- end }}
{{- if $c }}
{{- toYaml $c }}
{{- end }}
{{- end }}

{{/* "true" when the role receives telemetry (standalone, ingestor). */}}
{{- define "otel-swissknife.receives" -}}
{{- if has .Values.role (list "standalone" "ingestor") }}true{{ end -}}
{{- end }}

{{/* "true" when the role has the UI and the API (standalone, main). */}}
{{- define "otel-swissknife.hasUI" -}}
{{- if has .Values.role (list "standalone" "main") }}true{{ end -}}
{{- end }}

{{/* The port name of the health probes and the metrics: ui or metrics. */}}
{{- define "otel-swissknife.healthPort" -}}
{{- if include "otel-swissknife.hasUI" . }}ui{{ else }}metrics{{ end -}}
{{- end }}

{{/*
The pod count: replicas of the distributed roles, else 1. Each
pod needs its own instance id and its own volume, thus more than one pod
cannot have persistence or a fixed instance_id. A DaemonSet has one
pod for each node, thus the same rule applies.
*/}}
{{- define "otel-swissknife.replicas" -}}
{{- $n := 1 }}
{{- if ne .Values.role "standalone" }}{{ $n = int (.Values.replicas | default 1) }}{{ end }}
{{- $many := or (gt $n 1) (eq (include "otel-swissknife.kind" .) "DaemonSet") }}
{{- if and $many .Values.persistence.enabled }}{{ fail (printf "%s.replicas: more than one replica cannot share one persistence volume" .Values.role) }}{{ end }}
{{- if and $many (dig "instance_id" "" (.Values.config | default dict)) }}{{ fail (printf "%s.replicas: more than one replica cannot share one instance_id" .Values.role) }}{{ end }}
{{- $n -}}
{{- end }}

{{/*
"true" when Main has more than one replica, or config.cluster.leader_election.enabled:
the pods elect a leader, and the leader sets a label on its own pod
(docs/high-availability.md).
*/}}
{{- define "otel-swissknife.elected" -}}
{{- $on := dig "cluster" "leader_election" "enabled" false (.Values.config | default dict) }}
{{- if and (eq .Values.role "main") (or $on (gt (int (.Values.replicas | default 1)) 1)) }}true{{ end -}}
{{- end }}

{{/* The label of the pod that leads. */}}
{{- define "otel-swissknife.leaderLabel" -}}
{{- dig "cluster" "leader_election" "pod_label" "otel-swissknife.io/leader" (.Values.config | default dict) -}}
{{- end }}

{{/* The workload of the role: Deployment, or DaemonSet for ingestor.kind. */}}
{{- define "otel-swissknife.kind" -}}
{{- if eq .Values.role "ingestor" }}{{ .Values.kind | default "Deployment" }}{{ else }}Deployment{{ end -}}
{{- end }}

{{/*
The Service port number of a port name (ui, mcp, opamp) in ingress and
httpRoute paths. A port that is off stops the install with an error.
*/}}
{{- define "otel-swissknife.routePort" -}}
{{- $v := .context.Values }}
{{- if and (ne .port "ui") (not (get $v .port).enabled) }}
{{- fail (printf "a path uses port %s, but %s.enabled is false" .port .port) }}
{{- end }}
{{- get $v.service (printf "%sPort" .port) }}
{{- end }}

{{/*
The contexts of the release: one for each role that it deploys. Call with
(dict "root" $ "out" $list): it appends to $list.items. Each context has
the Values of its role (with .Values.role set) and, in the distributed
mode, the name of the role in .component. A role with its own
serviceAccount has .ownServiceAccount.
*/}}
{{- define "otel-swissknife.contexts" -}}
{{- $root := .root }}
{{- $v := $root.Values }}
{{- $roles := list "standalone" }}
{{- if eq $v.mode "distributed" }}
{{- $roles = list }}
{{- range $role := list "main" "ingestor" "analyzer" }}
{{- if ne (toString (get $v $role).enabled) "false" }}{{ $roles = append $roles $role }}{{ end }}
{{- end }}
{{- if not $roles }}{{ fail "mode distributed needs one or more of main.enabled, ingestor.enabled and analyzer.enabled" }}{{ end }}
{{- end }}
{{- $items := list }}
{{- range $role := $roles }}
{{- $vals := omit (deepCopy $v) "main" "ingestor" "analyzer" }}
{{- $component := "" }}
{{- if ne $role "standalone" }}
{{- $component = $role }}
{{- if ne $role "main" }}
{{- $_ := set (get $vals "ingress") "enabled" false }}
{{- $_ := set $vals "httpRoute" dict }}
{{- $_ := set (get $vals "mcp") "enabled" false }}
{{- $_ := set (get $vals "opamp") "enabled" false }}
{{- end }}
{{- if ne $role "ingestor" }}
{{- $_ := set (get $vals "arrow") "enabled" false }}
{{- $_ := set (get $vals "jaeger") "enabled" false }}
{{- end }}
{{- $own := deepCopy (get $v $role) }}
{{- if $own.serviceAccount }}{{ $_ := set $vals.serviceAccount "name" "" }}{{ end }}
{{- $vals = mergeOverwrite $vals $own }}
{{- $c := $vals.config | default dict }}
{{- $shared := mergeOverwrite (deepCopy ($v.sharedStorage | default dict)) ($c.shared_storage | default dict) }}
{{- if and (not $shared) (not $vals.existingConfigMap) }}
{{- fail "mode distributed needs sharedStorage (or config.shared_storage)" }}
{{- end }}
{{- if $shared }}{{ $_ := set $c "shared_storage" $shared }}{{ end }}
{{- $many := gt (int ($vals.replicas | default 1)) 1 }}
{{- if and (eq $role "main") (or $many (dig "cluster" "leader_election" "enabled" false $c)) }}
{{- $defaults := dict "enabled" true "pod_label" "otel-swissknife.io/leader" }}
{{- if and $many (not (dig "cluster" "leader_election" "enabled" true $c)) }}
{{- fail "main.replicas > 1 needs the leader election: remove main.config.cluster.leader_election.enabled: false" }}
{{- end }}
{{- $cluster := $c.cluster | default dict }}
{{- $_ := set $cluster "leader_election" (mergeOverwrite $defaults ($cluster.leader_election | default dict)) }}
{{- $_ := set $c "cluster" $cluster }}
{{- end }}
{{- $_ := set $vals "config" $c }}
{{- else if or (omit $v.main "enabled" "replicas") (gt (int ($v.main.replicas | default 1)) 1) (ne (int $v.ingestor.replicas) 1) $v.ingestor.headlessService (eq (toString $v.ingestor.kind) "DaemonSet") (ne (int $v.analyzer.replicas) 1) }}
{{- fail "main, ingestor and analyzer are for mode: distributed" }}
{{- end }}
{{- $_ := set $vals "role" $role }}
{{- $ctx := dict "Values" $vals "Chart" $root.Chart "Release" $root.Release "Capabilities" $root.Capabilities "Template" $root.Template "Files" $root.Files "component" $component }}
{{- if and $component (get $v $role).serviceAccount }}{{ $_ := set $ctx "ownServiceAccount" true }}{{ end }}
{{- $items = append $items $ctx }}
{{- end }}
{{- $_ := set .out "items" $items }}
{{- end }}

{{/*
The settings that the role cannot have stop the install with an error.
*/}}
{{- define "otel-swissknife.checkRole" -}}
{{- if not (include "otel-swissknife.hasUI" .) }}
{{- if .Values.ingress.enabled }}{{ fail (printf "%s.ingress.enabled: the %s role has no UI" .Values.role .Values.role) }}{{ end }}
{{- if .Values.mcp.enabled }}{{ fail (printf "%s.mcp.enabled: the %s role has no API; the MCP server runs with main" .Values.role .Values.role) }}{{ end }}
{{- if .Values.opamp.enabled }}{{ fail (printf "%s.opamp.enabled: the %s role has no management endpoints" .Values.role .Values.role) }}{{ end }}
{{- end }}
{{- if not (include "otel-swissknife.receives" .) }}
{{- if .Values.arrow.enabled }}{{ fail (printf "%s.arrow.enabled: the %s role does not receive telemetry" .Values.role .Values.role) }}{{ end }}
{{- if .Values.jaeger.enabled }}{{ fail (printf "%s.jaeger.enabled: the %s role does not receive telemetry" .Values.role .Values.role) }}{{ end }}
{{- end }}
{{- end }}

{{/* The ConfigMap holding config.yaml, or empty when no config file is passed. */}}
{{- define "otel-swissknife.configMapName" -}}
{{- if .Values.existingConfigMap }}
{{- .Values.existingConfigMap }}
{{- else if include "otel-swissknife.config" . }}
{{- include "otel-swissknife.fullname" . }}
{{- end }}
{{- end }}

{{/*
The TLS mode of the UI port, from ui.tls in config: "" (plain HTTP), "tls",
"require" (clients need a certificate) or "optional".
*/}}
{{- define "otel-swissknife.uiTLSMode" -}}
{{- include "otel-swissknife.tlsMode" (dig "ui" "tls" dict (.Values.config | default dict)) -}}
{{- end }}

{{/*
The TLS mode of the port of the health probes and the metrics: the UI port,
or the metrics port of an ingestor or an analyzer
(telemetry.metrics.prometheus.tls in config).
*/}}
{{- define "otel-swissknife.healthTLSMode" -}}
{{- if include "otel-swissknife.hasUI" . -}}
{{- include "otel-swissknife.uiTLSMode" . -}}
{{- else -}}
{{- include "otel-swissknife.tlsMode" (dig "telemetry" "metrics" "prometheus" "tls" dict (.Values.config | default dict)) -}}
{{- end -}}
{{- end }}

{{/* The TLS mode of a tls block of config. */}}
{{- define "otel-swissknife.tlsMode" -}}
{{- $tls := . | default dict -}}
{{- if $tls.cert_file -}}
{{- if $tls.client_ca_file -}}
{{- $tls.client_cert | default "require" -}}
{{- else -}}
tls
{{- end -}}
{{- end -}}
{{- end }}

{{/*
A probe of the UI port, changed for ui.tls: HTTPS for TLS, and a TCP probe
when clients need a certificate (a Kubernetes HTTP probe sends none).
Call with (dict "probe" .Values.livenessProbe "mode" $uiTLSMode).
*/}}
{{- define "otel-swissknife.uiProbe" -}}
{{- $probe := deepCopy .probe -}}
{{- if and $probe.httpGet .port (ne .port "ui") -}}
{{- $_ := set $probe.httpGet "port" .port -}}
{{- end -}}
{{- if and $probe.httpGet .mode -}}
{{- if eq .mode "require" -}}
{{- $_ := set $probe "tcpSocket" (dict "port" $probe.httpGet.port) -}}
{{- $_ := unset $probe "httpGet" -}}
{{- else if not $probe.httpGet.scheme -}}
{{- $_ := set $probe.httpGet "scheme" "HTTPS" -}}
{{- end -}}
{{- end -}}
{{- toYaml $probe -}}
{{- end }}

{{- define "otel-swissknife.mcpImage" -}}
{{- if .Values.mcp.image.digest }}
{{- printf "%s@%s" .Values.mcp.image.repository .Values.mcp.image.digest }}
{{- else }}
{{- printf "%s:%s" .Values.mcp.image.repository (.Values.mcp.image.tag | default .Chart.AppVersion) }}
{{- end }}
{{- end }}

{{/*
The TLS mode of the MCP port: "", "tls", "require" or "optional".
*/}}
{{- define "otel-swissknife.mcpTLSMode" -}}
{{- with .Values.mcp.tls.secret -}}
{{- if $.Values.mcp.tls.clientCAKey -}}
{{- $.Values.mcp.tls.clientCert | default "require" -}}
{{- else -}}
tls
{{- end -}}
{{- end -}}
{{- end }}

{{/*
The configuration file of the MCP server. Secrets are references to the
files that the chart mounts, never values.
*/}}
{{- define "otel-swissknife.mcpConfig" -}}
{{- $m := .Values.mcp -}}
{{- $uiTLS := include "otel-swissknife.uiTLSMode" . -}}
{{- $scheme := ternary "https" "http" (ne $uiTLS "") -}}
{{- $proxy := dict "url" ($m.proxyURL | default (printf "%s://127.0.0.1:%v" $scheme .Values.ports.ui)) "timeout" $m.proxyTimeout -}}
{{- if $m.proxyAuth.username -}}
{{- $_ := set $proxy "username" $m.proxyAuth.username -}}
{{- $_ := set $proxy "password" (printf "${file:/secrets/mcp-proxy-auth/%s}" $m.proxyAuth.passwordSecret.key) -}}
{{- end -}}
{{- $ptls := dict -}}
{{- with $m.proxyTLS.secret -}}
{{- if $m.proxyTLS.caKey }}{{ $_ := set $ptls "ca_file" (printf "/secrets/mcp-proxy-tls/%s" $m.proxyTLS.caKey) }}{{ end -}}
{{- if $m.proxyTLS.certKey }}{{ $_ := set $ptls "cert_file" (printf "/secrets/mcp-proxy-tls/%s" $m.proxyTLS.certKey) }}{{ end -}}
{{- if $m.proxyTLS.keyKey }}{{ $_ := set $ptls "key_file" (printf "/secrets/mcp-proxy-tls/%s" $m.proxyTLS.keyKey) }}{{ end -}}
{{- end -}}
{{- if $m.proxyTLS.insecureSkipVerify }}{{ $_ := set $ptls "insecure_skip_verify" true }}{{ end -}}
{{- if $ptls }}{{ $_ := set $proxy "tls" $ptls }}{{ end -}}
{{- $tokens := list -}}
{{- if $m.tokensSecret.name -}}
{{- range $m.tokensSecret.keys -}}
{{- $tokens = append $tokens (dict "name" . "role" "write" "token" (printf "${file:/secrets/mcp-tokens/%s}" .)) -}}
{{- end -}}
{{- range $m.tokensSecret.readKeys -}}
{{- $tokens = append $tokens (dict "name" . "role" "read" "token" (printf "${file:/secrets/mcp-tokens/%s}" .)) -}}
{{- end -}}
{{- end -}}
{{- $auth := dict "tokens" $tokens -}}
{{- if $m.basicAuth.users -}}
{{- $users := list -}}
{{- range $m.basicAuth.users -}}
{{- $u := dict "username" .username "role" .role -}}
{{- with .passwordKey }}{{ $_ := set $u "password" (printf "${file:/secrets/mcp-users/%s}" .) }}{{ end -}}
{{- with .passwordHashKey }}{{ $_ := set $u "password_hash" (printf "${file:/secrets/mcp-users/%s}" .) }}{{ end -}}
{{- $users = append $users $u -}}
{{- end -}}
{{- $_ := set $auth "basic" (dict "users" $users) -}}
{{- end -}}
{{- if $m.noAuth }}{{ $_ := set $auth "no_auth" true }}{{ end -}}
{{- with $m.oauth.issuer -}}
{{- $oauth := dict "issuer" . "resource" $m.oauth.resource -}}
{{- with $m.oauth.audience }}{{ $_ := set $oauth "audience" . }}{{ end -}}
{{- with $m.oauth.scopes }}{{ $_ := set $oauth "scopes" . }}{{ end -}}
{{- with $m.oauth.userClaim }}{{ $_ := set $oauth "user_claim" . }}{{ end -}}
{{- if or $m.oauth.roles.read $m.oauth.roles.write -}}
{{- $_ := set $oauth "roles" (dict "claim" $m.oauth.roles.claim "read" $m.oauth.roles.read "write" $m.oauth.roles.write) -}}
{{- end -}}
{{- $_ := set $auth "oauth" $oauth -}}
{{- end -}}
{{- $cfg := dict "listen" (printf "0.0.0.0:%v" $m.port) "path" $m.path "read_only" $m.readOnly "proxy" $proxy "auth" $auth "metrics" (dict "path" $m.metrics.path "enabled" $m.metrics.enabled) -}}
{{- if $m.metrics.tokensSecret.name -}}
{{- $_ := set $cfg.metrics "auth" (dict "tokens" (list (printf "${file:/secrets/mcp-metrics/%s}" $m.metrics.tokensSecret.key))) -}}
{{- end -}}
{{- with $m.metrics.groups }}{{ $_ := set $cfg.metrics "groups" . }}{{ end -}}
{{- $logs := dict -}}
{{- with $m.logs.level }}{{ $_ := set $logs "level" . }}{{ end -}}
{{- with $m.logs.format }}{{ $_ := set $logs "format" . }}{{ end -}}
{{- if $logs }}{{ $_ := set $cfg "logs" $logs }}{{ end -}}
{{- with $m.allowedHosts }}{{ $_ := set $cfg "allowed_hosts" . }}{{ end -}}
{{- if or $m.tools.allow $m.tools.deny -}}
{{- $_ := set $cfg "tools" (dict "allow" $m.tools.allow "deny" $m.tools.deny) -}}
{{- end -}}
{{- with $m.tls.secret -}}
{{- $stls := dict "cert_file" (printf "/secrets/mcp-tls/%s" $m.tls.certKey) "key_file" (printf "/secrets/mcp-tls/%s" $m.tls.keyKey) -}}
{{- if $m.tls.clientCAKey -}}
{{- $_ := set $stls "client_ca_file" (printf "/secrets/mcp-tls/%s" $m.tls.clientCAKey) -}}
{{- $_ := set $stls "client_cert" ($m.tls.clientCert | default "require") -}}
{{- end -}}
{{- $_ := set $cfg "tls" $stls -}}
{{- end -}}
{{- toYaml (mergeOverwrite $cfg (deepCopy $m.extraConfig)) -}}
{{- end }}
