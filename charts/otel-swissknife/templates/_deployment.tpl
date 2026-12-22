{{- define "otel-swissknife.deployment.yaml" -}}
{{- $configMap := include "otel-swissknife.configMapName" . }}
{{- $mcpTLS := include "otel-swissknife.mcpTLSMode" . }}
{{- include "otel-swissknife.checkRole" . }}
{{- $kind := include "otel-swissknife.kind" . }}
{{- $replicas := include "otel-swissknife.replicas" . }}
{{- $receives := include "otel-swissknife.receives" . }}
{{- $hasUI := include "otel-swissknife.hasUI" . }}
{{- $healthPort := include "otel-swissknife.healthPort" . }}
{{- $probeTLS := include "otel-swissknife.healthTLSMode" . }}
apiVersion: apps/v1
kind: {{ $kind }}
metadata:
  name: {{ include "otel-swissknife.fullname" . }}
  labels:
    {{- include "otel-swissknife.labels" . | nindent 4 }}
spec:
  {{- if hasKey .Values "replicaCount" }}
  {{- fail "replicaCount is not supported: otel-swissknife always runs one replica (see the chart README)" }}
  {{- end }}
  {{- if eq $kind "Deployment" }}
  # One replica in the standalone mode. The distributed roles share nothing
  # but the shared storage.
  replicas: {{ $replicas }}
  {{- end }}
  {{- if .Values.persistence.enabled }}
  # A ReadWriteOnce volume cannot be mounted by the old and the new pod at once.
  strategy:
    type: Recreate
  {{- end }}
  selector:
    matchLabels:
      {{- include "otel-swissknife.selectorLabels" . | nindent 6 }}
  template:
    metadata:
      annotations:
        {{- $config := include "otel-swissknife.config" . }}
        {{- if and $config (not .Values.existingConfigMap) }}
        # Rolls the pod when the config changes.
        checksum/config: {{ $config | sha256sum }}
        {{- end }}
        {{- if .Values.inlineFiles.files }}
        # Rolls the pod when an inline file changes.
        checksum/files: {{ toYaml .Values.inlineFiles.files | sha256sum }}
        {{- end }}
        {{- if .Values.mcp.enabled }}
        # Rolls the pod when the MCP server config changes.
        checksum/mcp: {{ include "otel-swissknife.mcpConfig" . | sha256sum }}
        {{- end }}
        {{- with .Values.podAnnotations }}
        {{- toYaml . | nindent 8 }}
        {{- end }}
      labels:
        {{- include "otel-swissknife.selectorLabels" . | nindent 8 }}
        {{- with .Values.podLabels }}
        {{- toYaml . | nindent 8 }}
        {{- end }}
    spec:
      {{- with .Values.imagePullSecrets }}
      imagePullSecrets:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      serviceAccountName: {{ include "otel-swissknife.serviceAccountName" . }}
      automountServiceAccountToken: {{ or .Values.serviceAccount.automount (eq (include "otel-swissknife.elected" .) "true") }}
      {{- with .Values.priorityClassName }}
      priorityClassName: {{ . }}
      {{- end }}
      securityContext:
        {{- toYaml .Values.podSecurityContext | nindent 8 }}
      {{- with .Values.initContainers }}
      initContainers:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      containers:
        - name: otel-swissknife
          image: {{ include "otel-swissknife.image" . | quote }}
          imagePullPolicy: {{ .Values.image.pullPolicy }}
          args:
            {{- if ne .Values.role "standalone" }}
            - --role={{ .Values.role }}
            {{- end }}
            {{- if $receives }}
            - --grpc-listen=0.0.0.0:{{ .Values.ports.otlpGrpc }}
            - --http-listen=0.0.0.0:{{ .Values.ports.otlpHttp }}
            {{- end }}
            {{- if .Values.arrow.enabled }}
            - --arrow-listen=0.0.0.0:{{ .Values.ports.arrow }}
            - --arrow-max-streams={{ .Values.arrow.maxStreams }}
            {{- end }}
            {{- if $hasUI }}
            - --ui-listen=0.0.0.0:{{ .Values.ports.ui }}
            {{- else }}
            - --metrics-listen=0.0.0.0:{{ .Values.ports.metrics }}
            {{- end }}
            {{- if .Values.opamp.enabled }}
            - --opamp-listen=0.0.0.0:{{ .Values.ports.opamp }}
            {{- end }}
            {{- if $configMap }}
            - --config=/etc/otel-swissknife/config.yaml
            {{- end }}
            {{- if .Values.persistence.enabled }}
            - --data-dir={{ .Values.persistence.mountPath }}
            {{- end }}
            {{- range .Values.extraArgs }}
            - {{ . | quote }}
            {{- end }}
          ports:
            {{- if $receives }}
            - name: otlp-grpc
              containerPort: {{ .Values.ports.otlpGrpc }}
              protocol: TCP
            - name: otlp-http
              containerPort: {{ .Values.ports.otlpHttp }}
              protocol: TCP
            {{- end }}
            {{- if .Values.arrow.enabled }}
            - name: arrow
              containerPort: {{ .Values.ports.arrow }}
              protocol: TCP
            {{- end }}
            {{- if $hasUI }}
            - name: ui
              containerPort: {{ .Values.ports.ui }}
              protocol: TCP
            {{- else }}
            - name: metrics
              containerPort: {{ .Values.ports.metrics }}
              protocol: TCP
            {{- end }}
            {{- if .Values.opamp.enabled }}
            - name: opamp
              containerPort: {{ .Values.ports.opamp }}
              protocol: TCP
            {{- end }}
            {{- if .Values.jaeger.enabled }}
            - name: jaeger-compact
              containerPort: {{ .Values.ports.jaegerCompact }}
              protocol: UDP
            - name: jaeger-binary
              containerPort: {{ .Values.ports.jaegerBinary }}
              protocol: UDP
            {{- end }}
          {{- $elected := include "otel-swissknife.elected" . }}
          {{- if or .Values.env .Values.extraEnv $elected }}
          env:
            {{- if $elected }}
            - name: POD_NAME
              valueFrom:
                fieldRef:
                  fieldPath: metadata.name
            - name: POD_UID
              valueFrom:
                fieldRef:
                  fieldPath: metadata.uid
            {{- end }}
            {{- range $name, $value := .Values.env }}
            - name: {{ $name }}
              value: {{ $value | quote }}
            {{- end }}
            {{- with .Values.extraEnv }}
            {{- toYaml . | nindent 12 }}
            {{- end }}
          {{- end }}
          {{- with .Values.envFrom }}
          envFrom:
            {{- toYaml . | nindent 12 }}
          {{- end }}
          {{- with .Values.startupProbe }}
          startupProbe:
            {{- include "otel-swissknife.uiProbe" (dict "probe" . "mode" $probeTLS "port" $healthPort) | nindent 12 }}
          {{- end }}
          {{- with .Values.livenessProbe }}
          livenessProbe:
            {{- include "otel-swissknife.uiProbe" (dict "probe" . "mode" $probeTLS "port" $healthPort) | nindent 12 }}
          {{- end }}
          {{- with .Values.readinessProbe }}
          readinessProbe:
            {{- include "otel-swissknife.uiProbe" (dict "probe" . "mode" $probeTLS "port" $healthPort) | nindent 12 }}
          {{- end }}
          resources:
            {{- toYaml .Values.resources | nindent 12 }}
          securityContext:
            {{- toYaml .Values.securityContext | nindent 12 }}
          volumeMounts:
            - name: tmp
              mountPath: /tmp
            {{- if $configMap }}
            - name: config
              mountPath: /etc/otel-swissknife
              readOnly: true
            {{- end }}
            {{- if .Values.persistence.enabled }}
            - name: data
              mountPath: {{ .Values.persistence.mountPath }}
            {{- end }}
            {{- range .Values.mountFiles }}
            - name: file-{{ .name }}
              mountPath: {{ .mountPath }}
              {{- with .subPath }}
              subPath: {{ . }}
              {{- end }}
              readOnly: true
            {{- end }}
            {{- if .Values.inlineFiles.files }}
            - name: inline-files
              mountPath: {{ .Values.inlineFiles.mountPath }}
              readOnly: true
            {{- end }}
            {{- with .Values.extraVolumeMounts }}
            {{- toYaml . | nindent 12 }}
            {{- end }}
        {{- if .Values.mcp.enabled }}
        {{- $m := .Values.mcp }}
        # The MCP server (docs/mcp.md). It calls the API of the proxy on
        # 127.0.0.1, inside the pod.
        - name: mcp
          image: {{ include "otel-swissknife.mcpImage" . | quote }}
          imagePullPolicy: {{ $m.image.pullPolicy }}
          args:
            - --config=/etc/otel-swissknife-mcp/mcp.yaml
            {{- range $m.extraArgs }}
            - {{ . | quote }}
            {{- end }}
          ports:
            - name: mcp
              containerPort: {{ $m.port }}
              protocol: TCP
          {{- with $m.extraEnv }}
          env:
            {{- toYaml . | nindent 12 }}
          {{- end }}
          {{- $probe := dict "httpGet" (dict "path" "/healthz" "port" "mcp" "scheme" (ternary "HTTPS" "HTTP" (ne $mcpTLS ""))) }}
          {{- if eq $mcpTLS "require" }}
          {{- $probe = dict "tcpSocket" (dict "port" "mcp") }}
          {{- end }}
          livenessProbe:
            {{- toYaml (merge (dict "periodSeconds" 10 "timeoutSeconds" 2 "failureThreshold" 3) $probe) | nindent 12 }}
          readinessProbe:
            {{- toYaml (merge (dict "periodSeconds" 5 "timeoutSeconds" 2 "failureThreshold" 2) $probe) | nindent 12 }}
          resources:
            {{- toYaml $m.resources | nindent 12 }}
          securityContext:
            {{- toYaml .Values.securityContext | nindent 12 }}
          volumeMounts:
            - name: mcp-config
              mountPath: /etc/otel-swissknife-mcp
              readOnly: true
            {{- if $m.tokensSecret.name }}
            - name: mcp-tokens
              mountPath: /secrets/mcp-tokens
              readOnly: true
            {{- end }}
            {{- if $m.basicAuth.users }}
            - name: mcp-users
              mountPath: /secrets/mcp-users
              readOnly: true
            {{- end }}
            {{- if $m.metrics.tokensSecret.name }}
            - name: mcp-metrics
              mountPath: /secrets/mcp-metrics
              readOnly: true
            {{- end }}
            {{- if $m.proxyAuth.username }}
            - name: mcp-proxy-auth
              mountPath: /secrets/mcp-proxy-auth
              readOnly: true
            {{- end }}
            {{- if $m.proxyTLS.secret }}
            - name: mcp-proxy-tls
              mountPath: /secrets/mcp-proxy-tls
              readOnly: true
            {{- end }}
            {{- if $m.tls.secret }}
            - name: mcp-tls
              mountPath: /secrets/mcp-tls
              readOnly: true
            {{- end }}
        {{- end }}
      volumes:
        - name: tmp
          emptyDir: {}
        {{- if $configMap }}
        - name: config
          configMap:
            name: {{ $configMap }}
        {{- end }}
        {{- if .Values.persistence.enabled }}
        - name: data
          persistentVolumeClaim:
            claimName: {{ .Values.persistence.existingClaim | default (include "otel-swissknife.fullname" .) }}
        {{- end }}
        {{- range .Values.mountFiles }}
        {{- if eq (len (compact (list .secret .configMap))) 1 | not }}
        {{- fail (printf "mountFiles %s: set exactly one of secret or configMap" .name) }}
        {{- end }}
        - name: file-{{ .name }}
          {{- if .secret }}
          secret:
            secretName: {{ .secret }}
          {{- else }}
          configMap:
            name: {{ .configMap }}
          {{- end }}
            {{- with .items }}
            items:
              {{- toYaml . | nindent 14 }}
            {{- end }}
            {{- with .defaultMode }}
            defaultMode: {{ . }}
            {{- end }}
            {{- if .optional }}
            optional: true
            {{- end }}
        {{- end }}
        {{- if .Values.inlineFiles.files }}
        - name: inline-files
          secret:
            secretName: {{ include "otel-swissknife.baseName" . }}-files
        {{- end }}
        {{- with .Values.extraVolumes }}
        {{- toYaml . | nindent 8 }}
        {{- end }}
        {{- if .Values.mcp.enabled }}
        - name: mcp-config
          configMap:
            name: {{ include "otel-swissknife.fullname" . }}-mcp
        {{- with .Values.mcp.tokensSecret.name }}
        - name: mcp-tokens
          secret:
            secretName: {{ . }}
        {{- end }}
        {{- if .Values.mcp.basicAuth.users }}
        - name: mcp-users
          secret:
            secretName: {{ .Values.mcp.basicAuth.secret }}
        {{- end }}
        {{- with .Values.mcp.metrics.tokensSecret.name }}
        - name: mcp-metrics
          secret:
            secretName: {{ . }}
        {{- end }}
        {{- if .Values.mcp.proxyAuth.username }}
        {{- if not .Values.mcp.proxyAuth.passwordSecret.name }}
        {{- fail "mcp.proxyAuth.username needs mcp.proxyAuth.passwordSecret.name" }}
        {{- end }}
        - name: mcp-proxy-auth
          secret:
            secretName: {{ .Values.mcp.proxyAuth.passwordSecret.name }}
        {{- end }}
        {{- with .Values.mcp.proxyTLS.secret }}
        - name: mcp-proxy-tls
          secret:
            secretName: {{ . }}
        {{- end }}
        {{- with .Values.mcp.tls.secret }}
        - name: mcp-tls
          secret:
            secretName: {{ . }}
        {{- end }}
        {{- end }}
      {{- with .Values.nodeSelector }}
      nodeSelector:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      {{- with .Values.affinity }}
      affinity:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      {{- with .Values.tolerations }}
      tolerations:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      {{- with .Values.topologySpreadConstraints }}
      topologySpreadConstraints:
        {{- toYaml . | nindent 8 }}
      {{- end }}
{{- end }}
