{{- define "otel-swissknife.servicemonitor.yaml" -}}
{{- if .Values.serviceMonitor.enabled }}
apiVersion: monitoring.coreos.com/v1
kind: ServiceMonitor
metadata:
  name: {{ include "otel-swissknife.fullname" . }}
  labels:
    {{- include "otel-swissknife.labels" . | nindent 4 }}
    {{- with .Values.serviceMonitor.labels }}
    {{- toYaml . | nindent 4 }}
    {{- end }}
spec:
  selector:
    matchLabels:
      {{- include "otel-swissknife.selectorLabels" . | nindent 6 }}
      {{- if include "otel-swissknife.elected" . }}
      otel-swissknife.io/service: replicas
      {{- end }}
  endpoints:
    - port: {{ include "otel-swissknife.healthPort" . }}
      path: {{ .Values.serviceMonitor.path }}
      interval: {{ .Values.serviceMonitor.interval }}
      scrapeTimeout: {{ .Values.serviceMonitor.scrapeTimeout }}
      {{- if or .Values.serviceMonitor.tlsConfig (include "otel-swissknife.healthTLSMode" .) }}
      scheme: https
      {{- end }}
      {{- range $key := list "tlsConfig" "authorization" "basicAuth" }}
      {{- with get $.Values.serviceMonitor $key }}
      {{ $key }}:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      {{- end }}
    {{- if and .Values.mcp.enabled (not .Values.mcp.metrics.disabled) }}
    - port: mcp
      path: {{ .Values.mcp.metrics.path }}
      interval: {{ .Values.serviceMonitor.interval }}
      scrapeTimeout: {{ .Values.serviceMonitor.scrapeTimeout }}
      {{- with .Values.mcp.metrics.tokensSecret }}
      {{- if .name }}
      authorization:
        credentials:
          name: {{ .name }}
          key: {{ .key }}
      {{- end }}
      {{- end }}
      {{- with .Values.mcp.serviceMonitorTLSConfig }}
      scheme: https
      tlsConfig:
        {{- toYaml . | nindent 8 }}
      {{- end }}
    {{- end }}
{{- end }}
{{- end }}
