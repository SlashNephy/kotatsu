{{/* fullname は、リソースの名前の前置き。 */}}
{{- define "kotatsu.fullname" -}}
{{- if contains .Chart.Name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name .Chart.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{/* labels は、すべてのリソースに付けるラベル。 */}}
{{- define "kotatsu.labels" -}}
app.kubernetes.io/name: {{ .Chart.Name }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Values.image.tag | default .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version }}
{{- end -}}

{{/* selectorLabels は、ロール (component) の Pod を選ぶラベル。引数は (dict "root" $ "component" 名前)。 */}}
{{- define "kotatsu.selectorLabels" -}}
app.kubernetes.io/name: {{ .root.Chart.Name }}
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/component: {{ .component }}
{{- end -}}

{{/*
image は、イメージの名前。引数は (dict "root" $ "ffmpeg" 真偽値)。FFmpeg が要るロールは -ffmpeg のイメージを使う。
digest を指定していれば、タグに加えて digest で固定する。
*/}}
{{- define "kotatsu.image" -}}
{{- $values := .root.Values.image -}}
{{- $tag := $values.tag | default .root.Chart.AppVersion -}}
{{- $name := printf "%s:%s" $values.repository $tag -}}
{{- $digest := $values.digest -}}
{{- if .ffmpeg -}}
{{- $name = printf "%s:%s-ffmpeg" $values.repository $tag -}}
{{- $digest = $values.ffmpegDigest -}}
{{- end -}}
{{- if $digest -}}
{{- printf "%s@%s" $name $digest -}}
{{- else -}}
{{- $name -}}
{{- end -}}
{{- end -}}

{{/*
optionalSecretEnv は、ref (Secret の名前とキー) の name があれば、KOTATSU_<env> を Secret から渡す環境変数。
引数は (dict "root" $ "env" 環境変数の KOTATSU_ の後ろ "ref" Secret の名前とキー "value" values のキーの名前)。
config に同じ設定があると、同じ環境変数が 2 つになるので、描画を止める。
*/}}
{{- define "kotatsu.optionalSecretEnv" -}}
{{- if and .ref .ref.name }}
{{- if hasKey .root.Values.config .env }}
{{- fail (printf "set either %s or config.%s, not both" .value .env) }}
{{- end }}
- name: {{ printf "KOTATSU_%s" .env }}
  {{- include "kotatsu.secretRef" .ref | nindent 2 }}
{{- end }}
{{- end -}}

{{/* secretRef は、Secret のキーから値を読む環境変数の valueFrom。引数は (dict "name" Secret の名前 "key" キー)。 */}}
{{- define "kotatsu.secretRef" -}}
valueFrom:
  secretKeyRef:
    name: {{ .name }}
    key: {{ .key }}
{{- end -}}

{{/*
trustedProxies は、KOTATSU_SERVER_TRUSTED_PROXIES の値 (ingress.trustedProxies をカンマでつないだもの)。
Ingress か HTTPRoute を使うのに、信頼するプロキシをどこにも設定していなければ、全リクエストが 400 になるので、描画を止める。
config.SERVER_TRUSTED_PROXIES でも渡せるが、両方に書くと同じ環境変数が 2 つになるので、どちらか一方にさせる。
*/}}
{{- define "kotatsu.trustedProxies" -}}
{{- $fromConfig := hasKey .Values.config "SERVER_TRUSTED_PROXIES" -}}
{{- if and .Values.ingress.trustedProxies $fromConfig -}}
{{- fail "set either ingress.trustedProxies or config.SERVER_TRUSTED_PROXIES, not both" -}}
{{- end -}}
{{- if and .Values.ingress.enabled (not .Values.ingress.trustedProxies) (not $fromConfig) -}}
{{- fail "ingress.trustedProxies is required when ingress.enabled is true; set the CIDR of the ingress controller's Pods (e.g. the Pod network), or every request through the ingress is rejected with 400" -}}
{{- end -}}
{{- if and .Values.httpRoute.enabled (not .Values.ingress.trustedProxies) (not $fromConfig) -}}
{{- fail "ingress.trustedProxies is required when httpRoute.enabled is true; set the CIDR of the Gateway's Pods (e.g. the Pod network), or every request through the Gateway is rejected with 400" -}}
{{- end -}}
{{- join "," .Values.ingress.trustedProxies -}}
{{- end -}}

{{/* pools は、KOTATSU_STORAGE_POOLS の値 (プール ID=マウント先 をカンマでつないだもの)。 */}}
{{- define "kotatsu.pools" -}}
{{- $pools := list -}}
{{- range .Values.storage.pools -}}
{{- $pools = append $pools (printf "%s=/var/lib/kotatsu/pools/%s" .id .id) -}}
{{- end -}}
{{- join "," $pools -}}
{{- end -}}

{{/*
env は、すべてのコンテナに渡す環境変数。
インスタンスの登録簿には、Pod の IP を載せる (設計書 1.2)。Pod のホスト名では、tenban から kyusu に届かないため。
*/}}
{{- define "kotatsu.env" -}}
- name: POD_IP
  valueFrom:
    fieldRef:
      fieldPath: status.podIP
- name: KOTATSU_SERVER_LISTEN
  value: ":8080"
- name: KOTATSU_SERVER_ADVERTISE_HOST
  value: "$(POD_IP)"
- name: KOTATSU_METRICS_LISTEN
  value: ":9090"
{{- if .Values.metrics.pprof }}
- name: KOTATSU_METRICS_PPROF
  value: "true"
{{- end }}
{{- with include "kotatsu.trustedProxies" . }}
- name: KOTATSU_SERVER_TRUSTED_PROXIES
  value: {{ . | quote }}
{{- end }}
- name: KOTATSU_DATABASE_URL
  {{- include "kotatsu.secretRef" .Values.secrets.databaseURL | nindent 2 }}
- name: KOTATSU_AUTH_SECRET_KEY
  {{- include "kotatsu.secretRef" .Values.secrets.secretKey | nindent 2 }}
{{- include "kotatsu.optionalSecretEnv" (dict "root" . "env" "TUNER_URL" "ref" .Values.secrets.tunerURL "value" "secrets.tunerURL") }}
{{- include "kotatsu.optionalSecretEnv" (dict "root" . "env" "AUTH_OIDC_CLIENT_SECRET" "ref" .Values.secrets.oidcClientSecret "value" "secrets.oidcClientSecret") }}
{{- with include "kotatsu.pools" . }}
- name: KOTATSU_STORAGE_POOLS
  value: {{ . | quote }}
{{- end }}
{{- if and .Values.storage.pools (not .Values.storage.data.volume) }}
{{- fail "storage.data.volume is required when storage.pools is set" }}
{{- end }}
{{- include "kotatsu.dataDirEnv" . }}
{{- if and .Values.storage.timeshift.volume (not .Values.storage.data.volume) }}
{{- fail "storage.data.volume is required when storage.timeshift is set" }}
{{- end }}
{{- if .Values.storage.timeshift.volume }}
- name: KOTATSU_STORAGE_TIMESHIFT_DIR
  value: /var/lib/kotatsu/timeshift
{{- end }}
- name: KOTATSU_KYUSU_WORK_DIR
  value: /var/lib/kotatsu/work
{{- include "kotatsu.otlpMetricsEnv" . }}
{{- include "kotatsu.configEnv" . }}
{{- with .Values.extraEnv }}
{{ toYaml . }}
{{- end }}
{{- end -}}

{{/*
dataDirEnv は、storage.data.volume があれば、データディレクトリを渡す環境変数。
マイグレーションの Job にも渡す。ライブラリを設定すると、kotatsu migrate も設定の検査でデータディレクトリを求めるため (#2324)。
*/}}
{{- define "kotatsu.dataDirEnv" -}}
{{- if .Values.storage.data.volume }}
- name: KOTATSU_STORAGE_DATA_DIR
  value: /var/lib/kotatsu/data
{{- end }}
{{- end -}}

{{/*
otlpMetricsEnv は、metrics.otlp から作る、OTLP でメトリクスを送る環境変数 (設計書 11.3)。空の項目は渡さず、Kotatsu の既定値を使う。
config に同じ設定があると、同じ環境変数が 2 つになるので、描画を止める。
*/}}
{{- define "kotatsu.otlpMetricsEnv" -}}
{{- $otlp := .Values.metrics.otlp -}}
{{- $values := dict "TELEMETRY_OTLP_METRICS_ENDPOINT" $otlp.endpoint "TELEMETRY_OTLP_METRICS_PROTOCOL" $otlp.protocol "TELEMETRY_OTLP_METRICS_INTERVAL_SECONDS" (ternary "" (toString $otlp.intervalSeconds) (eq (int $otlp.intervalSeconds) 0)) "TELEMETRY_OTLP_METRICS_EXCLUDE" (join "," $otlp.exclude) -}}
{{- range $env := keys $values | sortAlpha }}
{{- $value := get $values $env }}
{{- if $value }}
{{- if hasKey $.Values.config $env }}
{{- fail (printf "set either metrics.otlp or config.%s, not both" $env) }}
{{- end }}
- name: {{ printf "KOTATSU_%s" $env }}
  value: {{ $value | quote }}
{{- end }}
{{- end }}
{{- include "kotatsu.optionalSecretEnv" (dict "root" . "env" "TELEMETRY_OTLP_METRICS_HEADERS" "ref" $otlp.headers "value" "metrics.otlp.headers") }}
{{- end -}}

{{/*
configEnv は、values の config から作る環境変数 (KOTATSU_ の後ろの名前と値)。
マイグレーションの Job にも渡す。DATABASE_POOLER などを渡さないと、マイグレーションが失敗することがある。
*/}}
{{- define "kotatsu.configEnv" -}}
{{- range $name, $value := .Values.config }}
- name: {{ printf "KOTATSU_%s" $name }}
  value: {{ $value | toString | quote }}
{{- end }}
{{- end -}}

{{/*
volumeMounts は、コンテナにマウントするもの。ルートファイルシステムは読み取り専用なので、書く場所は emptyDir にする。
引数は (dict "root" $ "pools" 真偽値 "backup" 真偽値)。pools が true なら、録画の保存先プールと、データとタイムシフトのディレクトリもマウントする。
backup が true なら、定期のバックアップを出力するディレクトリもマウントする (#1926)。
volume の名前は、プール ID に使える _ を含められないので、プールの並びの番号にする。
*/}}
{{- define "kotatsu.volumeMounts" -}}
- name: tmp
  mountPath: /tmp
- name: work
  mountPath: /var/lib/kotatsu/work
{{- if .pools }}
{{- range $i, $pool := .root.Values.storage.pools }}
- name: {{ printf "pool-%d" $i }}
  mountPath: {{ printf "/var/lib/kotatsu/pools/%s" $pool.id }}
{{- end }}
{{- if .root.Values.storage.data.volume }}
- name: data
  mountPath: /var/lib/kotatsu/data
{{- end }}
{{- if .root.Values.storage.timeshift.volume }}
- name: timeshift
  mountPath: /var/lib/kotatsu/timeshift
{{- end }}
{{- end }}
{{- if .backup }}
- name: backup
  mountPath: /var/lib/kotatsu/backups
{{- end }}
{{- end -}}

{{/* volumes は、volumeMounts に対応する Pod の volume。引数は volumeMounts と同じものに、作業ディレクトリの容量の上限 "workSizeLimit" (空なら上限なし) を足す。 */}}
{{- define "kotatsu.volumes" -}}
- name: tmp
  emptyDir: {}
- name: work
  {{- with .workSizeLimit }}
  emptyDir:
    sizeLimit: {{ . }}
  {{- else }}
  emptyDir: {}
  {{- end }}
{{- if .pools }}
{{- range $i, $pool := .root.Values.storage.pools }}
- name: {{ printf "pool-%d" $i }}
  {{- toYaml $pool.volume | nindent 2 }}
{{- end }}
{{- with .root.Values.storage.data.volume }}
- name: data
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .root.Values.storage.timeshift.volume }}
- name: timeshift
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- end }}
{{- if .backup }}
- name: backup
  {{- toYaml .root.Values.backup.volume | nindent 2 }}
{{- end }}
{{- end -}}

{{/*
probe は、コンテナの liveness か readiness のプローブ。引数は (dict "root" $ "pod" 設定 "kind" "liveness" か "readiness" "path" 確認するパス)。
values の probes に、ロール (all や roles の各ロール) の probes を重ねたものを、httpGet に足す。
*/}}
{{- define "kotatsu.probe" -}}
{{- $base := index (.root.Values.probes | default dict) .kind | default dict -}}
{{- $override := index (.pod.probes | default dict) .kind | default dict -}}
{{- $probe := mergeOverwrite (deepCopy $base) (deepCopy $override) -}}
httpGet:
  path: {{ .path }}
  port: http
{{- with $probe }}
{{ toYaml . }}
{{- end }}
{{- end -}}

{{/*
podAnnotations は、ロールの Pod に付ける annotation (YAML)。引数は (dict "root" $ "pod" 設定)。
全体の podAnnotations に、all やロールの podAnnotations をキーごとに重ね、同じキーはロールのほうを使う。
*/}}
{{- define "kotatsu.podAnnotations" -}}
{{- toYaml (mergeOverwrite (deepCopy (.root.Values.podAnnotations | default dict)) (deepCopy (.pod.podAnnotations | default dict))) -}}
{{- end -}}

{{/*
podLabels は、ロールの Pod に足すラベル (YAML)。引数は (dict "root" $ "pod" 設定)。重ね方は podAnnotations と同じ。
Chart が付けるラベルは、selector や Service と食い違わないよう、上書きさせずに描画を止める。
*/}}
{{- define "kotatsu.podLabels" -}}
{{- $labels := mergeOverwrite (deepCopy (.root.Values.podLabels | default dict)) (deepCopy (.pod.podLabels | default dict)) -}}
{{- range $key := list "app.kubernetes.io/name" "app.kubernetes.io/instance" "app.kubernetes.io/version" "app.kubernetes.io/managed-by" "app.kubernetes.io/component" "helm.sh/chart" -}}
{{- if hasKey $labels $key -}}
{{- fail (printf "podLabels must not set %s, which the chart sets" $key) -}}
{{- end -}}
{{- end -}}
{{- toYaml $labels -}}
{{- end -}}

{{/* deployment は、ロールの Deployment。引数は (dict "root" $ "component" 名前 "args" 引数 "pod" 設定 "replicas" 台数 "ffmpeg" 真偽値 "pools" 真偽値)。 */}}
{{- define "kotatsu.deployment" -}}
{{- $root := .root -}}
{{- /* 定期のバックアップは nekonote が出力するので、all と nekonote にだけ出力先を渡す (#1926)。 */ -}}
{{- $backup := and (not (empty $root.Values.backup.volume)) (has .component (list "all" "nekonote")) -}}
{{- if and (not (empty $root.Values.backup.volume)) (hasKey $root.Values.config "BACKUP_DIR") }}
{{- fail "set either backup.volume or config.BACKUP_DIR, not both" }}
{{- end }}
apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{ printf "%s-%s" (include "kotatsu.fullname" $root) .component }}
  namespace: {{ $root.Release.Namespace }}
  labels:
    {{- include "kotatsu.labels" $root | nindent 4 }}
    app.kubernetes.io/component: {{ .component }}
spec:
  replicas: {{ .replicas }}
  selector:
    matchLabels:
      {{- include "kotatsu.selectorLabels" (dict "root" $root "component" .component) | nindent 6 }}
  template:
    metadata:
      {{- with include "kotatsu.podAnnotations" (dict "root" $root "pod" .pod) | fromYaml }}
      annotations:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      labels:
        {{- include "kotatsu.labels" $root | nindent 8 }}
        app.kubernetes.io/component: {{ .component }}
        {{- with include "kotatsu.podLabels" (dict "root" $root "pod" .pod) | fromYaml }}
        {{- toYaml . | nindent 8 }}
        {{- end }}
    spec:
      {{- with $root.Values.imagePullSecrets }}
      imagePullSecrets:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      {{- with .pod.serviceAccountName | default $root.Values.serviceAccountName }}
      serviceAccountName: {{ . }}
      {{- end }}
      automountServiceAccountToken: {{ $root.Values.automountServiceAccountToken }}
      securityContext:
        {{- toYaml $root.Values.podSecurityContext | nindent 8 }}
      {{- with .pod.priorityClassName | default $root.Values.priorityClassName }}
      priorityClassName: {{ . }}
      {{- end }}
      {{- with .pod.runtimeClassName }}
      runtimeClassName: {{ . }}
      {{- end }}
      terminationGracePeriodSeconds: {{ .pod.terminationGracePeriodSeconds }}
      containers:
        - name: kotatsu
          image: {{ include "kotatsu.image" (dict "root" $root "ffmpeg" .ffmpeg) }}
          imagePullPolicy: {{ $root.Values.image.pullPolicy }}
          args:
            {{- toYaml .args | nindent 12 }}
          env:
            {{- include "kotatsu.env" $root | nindent 12 }}
            {{- if $backup }}
            - name: KOTATSU_BACKUP_DIR
              value: /var/lib/kotatsu/backups
            {{- end }}
          {{- with $root.Values.extraEnvFrom }}
          envFrom:
            {{- toYaml . | nindent 12 }}
          {{- end }}
          ports:
            - name: http
              containerPort: 8080
            - name: metrics
              containerPort: 9090
          livenessProbe:
            {{- include "kotatsu.probe" (dict "root" $root "pod" .pod "kind" "liveness" "path" "/healthz") | nindent 12 }}
          readinessProbe:
            {{- include "kotatsu.probe" (dict "root" $root "pod" .pod "kind" "readiness" "path" "/readyz") | nindent 12 }}
          {{- with .pod.preStopSleepSeconds }}
          lifecycle:
            preStop:
              sleep:
                seconds: {{ . }}
          {{- end }}
          securityContext:
            {{- toYaml $root.Values.securityContext | nindent 12 }}
          resources:
            {{- toYaml .pod.resources | nindent 12 }}
          volumeMounts:
            {{- include "kotatsu.volumeMounts" (dict "root" $root "pools" .pools "backup" $backup) | nindent 12 }}
      volumes:
        {{- include "kotatsu.volumes" (dict "root" $root "pools" .pools "backup" $backup "workSizeLimit" .pod.workSizeLimit) | nindent 8 }}
      {{- with .pod.nodeSelector }}
      nodeSelector:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      {{- with .pod.tolerations }}
      tolerations:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      {{- /* affinity が空で 2 台以上なら、同じロールの Pod をなるべく別のノードに置く。preferred なので、置ける先が 1 つでも Pending にしない。 */}}
      {{- if .pod.affinity }}
      affinity:
        {{- toYaml .pod.affinity | nindent 8 }}
      {{- else if gt (int .replicas) 1 }}
      affinity:
        podAntiAffinity:
          preferredDuringSchedulingIgnoredDuringExecution:
            - weight: 100
              podAffinityTerm:
                topologyKey: kubernetes.io/hostname
                labelSelector:
                  matchLabels:
                    {{- include "kotatsu.selectorLabels" (dict "root" $root "component" .component) | nindent 20 }}
      {{- end }}
{{- end -}}
