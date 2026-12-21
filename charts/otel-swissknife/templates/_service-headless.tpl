{{- define "otel-swissknife.service-headless.yaml" -}}
{{- if and (eq .Values.role "ingestor") .Values.headlessService }}
# One DNS record for each ready ingestor pod, for the dns resolver of the
# Collector loadbalancing exporter (docs/roles.md#load-balancing).
apiVersion: v1
kind: Service
metadata:
  name: {{ include "otel-swissknife.fullname" . }}-headless
  labels:
    {{- include "otel-swissknife.labels" . | nindent 4 }}
spec:
  clusterIP: None
  selector:
    {{- include "otel-swissknife.selectorLabels" . | nindent 4 }}
  ports:
    - name: otlp-grpc
      port: {{ .Values.ports.otlpGrpc }}
      targetPort: otlp-grpc
      protocol: TCP
      appProtocol: grpc
    - name: otlp-http
      port: {{ .Values.ports.otlpHttp }}
      targetPort: otlp-http
      protocol: TCP
      appProtocol: http
{{- end }}
{{- end }}
