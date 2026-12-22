{{- define "otel-swissknife.configmap-mcp.yaml" -}}
{{- if .Values.mcp.enabled }}
{{- if and (not .Values.mcp.tokensSecret.name) (not .Values.mcp.basicAuth.users) (not .Values.mcp.oauth.issuer) (not .Values.mcp.noAuth) }}
{{- fail "mcp.enabled needs mcp.tokensSecret (bearer tokens for the MCP clients), mcp.basicAuth, mcp.oauth or mcp.noAuth: true (see the chart README)" }}
{{- end }}
{{- if and .Values.mcp.basicAuth.users (not .Values.mcp.basicAuth.secret) }}
{{- fail "mcp.basicAuth.users needs mcp.basicAuth.secret: the Secret with the passwords" }}
{{- end }}
{{- if and .Values.mcp.oauth.issuer (not .Values.mcp.oauth.resource) }}
{{- fail "mcp.oauth.issuer needs mcp.oauth.resource: the URL that the MCP clients use" }}
{{- end }}
# The configuration of the MCP server sidecar. It holds no secrets: they are
# ${file:...} references to the mounted Secrets.
apiVersion: v1
kind: ConfigMap
metadata:
  name: {{ include "otel-swissknife.fullname" . }}-mcp
  labels:
    {{- include "otel-swissknife.labels" . | nindent 4 }}
data:
  mcp.yaml: |
    {{- include "otel-swissknife.mcpConfig" . | nindent 4 }}
{{- end }}
{{- end }}
