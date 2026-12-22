{{- define "otel-swissknife.service.yaml" -}}
apiVersion: v1
kind: Service
metadata:
  name: {{ include "otel-swissknife.fullname" . }}
  labels:
    {{- include "otel-swissknife.labels" . | nindent 4 }}
  {{- with .Values.service.annotations }}
  annotations:
    {{- toYaml . | nindent 4 }}
  {{- end }}
spec:
  type: {{ .Values.service.type }}
  {{- with .Values.service.extraSpec }}
  {{- toYaml . | nindent 2 }}
  {{- end }}
  selector:
    {{- include "otel-swissknife.selectorLabels" . | nindent 4 }}
    {{- if include "otel-swissknife.elected" . }}
    # Only the Main that leads.
    {{ include "otel-swissknife.leaderLabel" . }}: "true"
    {{- end }}
  ports:
    {{- if include "otel-swissknife.receives" . }}
    - name: otlp-grpc
      port: {{ .Values.service.otlpGrpcPort }}
      targetPort: otlp-grpc
      protocol: TCP
      appProtocol: grpc
    - name: otlp-http
      port: {{ .Values.service.otlpHttpPort }}
      targetPort: otlp-http
      protocol: TCP
      appProtocol: http
    {{- end }}
    {{- if .Values.arrow.enabled }}
    - name: arrow
      port: {{ .Values.service.arrowPort }}
      targetPort: arrow
      protocol: TCP
      appProtocol: grpc
    {{- end }}
    {{- if include "otel-swissknife.hasUI" . }}
    - name: ui
      port: {{ .Values.service.uiPort }}
      targetPort: ui
      protocol: TCP
      appProtocol: {{ ternary "https" "http" (ne (include "otel-swissknife.uiTLSMode" .) "") }}
    {{- else }}
    - name: metrics
      port: {{ .Values.service.metricsPort }}
      targetPort: metrics
      protocol: TCP
      appProtocol: http
    {{- end }}
    {{- if .Values.opamp.enabled }}
    - name: opamp
      port: {{ .Values.service.opampPort }}
      targetPort: opamp
      protocol: TCP
      appProtocol: http
    {{- end }}
    {{- if .Values.jaeger.enabled }}
    - name: jaeger-compact
      port: {{ .Values.service.jaegerCompactPort }}
      targetPort: jaeger-compact
      protocol: UDP
    - name: jaeger-binary
      port: {{ .Values.service.jaegerBinaryPort }}
      targetPort: jaeger-binary
      protocol: UDP
    {{- end }}
    {{- if .Values.mcp.enabled }}
    - name: mcp
      port: {{ .Values.service.mcpPort }}
      targetPort: mcp
      protocol: TCP
      appProtocol: {{ ternary "https" "http" (ne (include "otel-swissknife.mcpTLSMode" .) "") }}
    {{- end }}
{{- end }}
