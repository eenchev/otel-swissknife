{{- define "otel-swissknife.configmap.yaml" -}}
{{- $config := include "otel-swissknife.config" . }}
{{- if and $config (not .Values.existingConfigMap) }}
apiVersion: v1
kind: ConfigMap
metadata:
  name: {{ include "otel-swissknife.fullname" . }}
  labels:
    {{- include "otel-swissknife.labels" . | nindent 4 }}
data:
  config.yaml: |
    {{- $config | nindent 4 }}
{{- end }}
{{- end }}
