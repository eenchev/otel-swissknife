{{- define "otel-swissknife.leader-rbac.yaml" -}}
{{- if include "otel-swissknife.elected" . }}
# The Main that leads sets a label on its own pod.
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: {{ include "otel-swissknife.fullname" . }}-leader
  labels:
    {{- include "otel-swissknife.labels" . | nindent 4 }}
rules:
  - apiGroups: [""]
    resources: [pods]
    verbs: [patch]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: {{ include "otel-swissknife.fullname" . }}-leader
  labels:
    {{- include "otel-swissknife.labels" . | nindent 4 }}
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: {{ include "otel-swissknife.fullname" . }}-leader
subjects:
  - kind: ServiceAccount
    name: {{ include "otel-swissknife.serviceAccountName" . }}
    namespace: {{ .Release.Namespace }}
{{- end }}
{{- end }}
