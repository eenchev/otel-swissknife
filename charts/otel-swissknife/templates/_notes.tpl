{{- define "otel-swissknife.notes" -}}
{{- $r := .Values.config.receivers | default dict }}
{{- $g := $r.grpc | default dict }}
{{- $h := $r.http | default dict }}
OTEL SwissKnife is running as {{ include "otel-swissknife.fullname" . }} in {{ .Release.Namespace }} (role {{ .Values.role }}).
{{- $svc := printf "%s.%s.svc" (include "otel-swissknife.fullname" .) .Release.Namespace }}
{{- if include "otel-swissknife.receives" . }}

Point your OTLP exporters at it instead of their backend:

  gRPC: {{ include "otel-swissknife.fullname" . }}.{{ .Release.Namespace }}.svc:{{ .Values.service.otlpGrpcPort }}
  HTTP: http{{ if $h.tls }}s{{ end }}://{{ include "otel-swissknife.fullname" . }}.{{ .Release.Namespace }}.svc:{{ .Values.service.otlpHttpPort }}
{{- if .Values.arrow.enabled }}
  OTel Arrow: {{ $svc }}:{{ .Values.service.arrowPort }}
{{- end }}
{{- if .Values.jaeger.enabled }}
  Jaeger agent (UDP): {{ $svc }}:{{ .Values.service.jaegerCompactPort }} (compact), :{{ .Values.service.jaegerBinaryPort }} (binary)
{{- end }}
{{- if .Values.opamp.enabled }}

Collectors and SDKs connect to the OpAMP server at
  ws://{{ $svc }}:{{ .Values.service.opampPort }}/v1/opamp
{{- end }}
{{- if .Values.mcp.enabled }}

MCP clients connect to
  http{{ if .Values.mcp.tls.secret }}s{{ end }}://{{ $svc }}:{{ .Values.service.mcpPort }}{{ .Values.mcp.path }}
{{- end }}

{{- if not (or $g.tokens $h.tokens ($g.tls | default dict).client_ca_file ($h.tls | default dict).client_ca_file) }}

The OTLP receivers have no authentication: every pod that can reach the
Service can send data. To add bearer tokens or mTLS, see "Receiver
authentication" in the chart README.
{{- end }}
{{- end }}
{{- if not (include "otel-swissknife.hasUI" .) }}

This role has no UI and no API. /metrics, /livez and /readyz are at
  http://{{ $svc }}:{{ .Values.service.metricsPort }}
Limit the access to this port with a NetworkPolicy. The UI is on the main
role.
{{- else }}

Open the web UI:
{{- if .Values.ingress.enabled }}
{{- range .Values.ingress.hosts }}
  http{{ if $.Values.ingress.tls }}s{{ end }}://{{ .host }}
{{- end }}
{{- else if and (.Values.httpRoute | default dict).enabled .Values.httpRoute.hostnames }}
{{- range .Values.httpRoute.hostnames }}
  https://{{ . }} (http:// when the listener of the Gateway has no TLS)
{{- end }}
{{- else }}
  kubectl -n {{ .Release.Namespace }} port-forward svc/{{ include "otel-swissknife.fullname" . }} {{ .Values.service.uiPort }}:{{ .Values.service.uiPort }}
  then http://127.0.0.1:{{ .Values.service.uiPort }}
{{- end }}

The UI shows captured telemetry, which can hold sensitive attributes: keep it
behind authentication when it is reachable by others.
{{- end }}
{{- end }}
