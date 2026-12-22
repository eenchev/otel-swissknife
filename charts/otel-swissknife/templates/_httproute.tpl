{{- define "otel-swissknife.httproute.yaml" -}}
{{- $r := .Values.httpRoute | default dict }}
{{- if $r.enabled }}
{{- if not $r.parentRefs }}
{{- fail "httpRoute.enabled needs httpRoute.parentRefs: the Gateway that serves the route" }}
{{- end }}
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: {{ include "otel-swissknife.fullname" . }}
  labels:
    {{- include "otel-swissknife.labels" . | nindent 4 }}
  {{- with $r.annotations }}
  annotations:
    {{- toYaml . | nindent 4 }}
  {{- end }}
spec:
  parentRefs:
    {{- toYaml $r.parentRefs | nindent 4 }}
  {{- with $r.hostnames }}
  hostnames:
    {{- toYaml . | nindent 4 }}
  {{- end }}
  rules:
    {{- range $r.paths }}
    - matches:
        - path:
            type: PathPrefix
            value: {{ .path }}
      backendRefs:
        - name: {{ include "otel-swissknife.fullname" $ }}
          port: {{ include "otel-swissknife.routePort" (dict "context" $ "port" (.port | default "ui")) }}
    {{- end }}
{{- end }}
{{- end }}
