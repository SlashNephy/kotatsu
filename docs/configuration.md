# 設定

Kotatsuの設定は、YAMLのファイルか、`KOTATSU_`で始まる環境変数で渡します。
どちらで渡しても、使える項目は同じです。

ここに書くのは、起動とインフラに要る設定だけです（設計書 11.2）。
機能と外部の連携に関わる設定は、DBに保存し、管理者の画面（`/admin`以下）から変えます。
録画設定の既定値、EPGと監査ログの保持期間、Webhook、通知、外部のサービスとの連携などが当たります。

### 画面に移した項目

次の項目は、前のバージョンでは設定ファイルと環境変数で渡していましたが、管理者の画面で変えるようにしました（#1869）。
設定ファイルや環境変数に残っていても、Kotatsuは起動します。値は読まずに無視し、起動するときに項目の名前と変える画面をログで警告します。
今の値を引き継がないので、画面で設定し直してから、設定ファイルと環境変数から消してください。

| 前の項目 | 前の環境変数 | 変える画面 |
| --- | --- | --- |
| `audit.retention_days` | `KOTATSU_AUDIT_RETENTION_DAYS` | 保持期間（`/admin/retention`）の「監査ログ」 |
| `audit.client_info_retention_days` | `KOTATSU_AUDIT_CLIENT_INFO_RETENTION_DAYS` | 保持期間（`/admin/retention`）の「監査ログ」 |
| `auth.hibp.enabled` | `KOTATSU_AUTH_HIBP_ENABLED` | 連携（`/admin/integrations`）の「漏れたパスワードの確認」 |
| `web_push.subject` | `KOTATSU_WEB_PUSH_SUBJECT` | 連携（`/admin/integrations`）の「Web Pushの送り手」 |
| `thumbnail.disable_preview` | `KOTATSU_THUMBNAIL_DISABLE_PREVIEW` | 録画の既定値（`/admin/recording`）の「後処理」。入れるか切るかが逆になり、「シークバーのプレビュー画像を作る」を切ります |
| `power.manage_sleep` | `KOTATSU_POWER_MANAGE_SLEEP` | 録画の既定値（`/admin/recording`）の「OSのスリープ」 |
| `captions.threads` | `KOTATSU_CAPTIONS_THREADS` | 録画の既定値（`/admin/recording`）の「後処理」 |
| `jikkyo.channels` | `KOTATSU_JIKKYO_CHANNELS` | サービス（`/admin/services`）の「ニコニコ実況のチャンネル」。サービスごとに`jk1`のようなチャンネルを入れます |

## 設定の読み込み

YAMLのファイルは、`--config`か環境変数`KOTATSU_CONFIG`でパスを渡します。

```bash
kotatsu all --config /etc/kotatsu/config.yaml
```

設定を読み込む順番は、次のとおりです。
同じ項目を何度も指定したときは、後のものを使います。

1. 既定値
2. YAMLのファイル
3. `KOTATSU_`で始まる環境変数
4. 名前が`_FILE`で終わる環境変数で指定したファイル

環境変数の名前は、YAMLのキーを`_`でつないで大文字にし、先頭に`KOTATSU_`を付けたものです。
たとえば、`database.url`は`KOTATSU_DATABASE_URL`になります。

値の形式は、項目の型で決まります。

| 型 | YAML | 環境変数 |
| --- | --- | --- |
| 文字列 | `listen: ":8080"` | `KOTATSU_SERVER_LISTEN=:8080` |
| 真偽値 | `pooler: true` | `KOTATSU_DATABASE_POOLER=true` |
| 一覧 | `scopes: [openid, email]` | `KOTATSU_AUTH_OIDC_SCOPES=openid,email` |
| 対応 | `pools: {main: /mnt/main/kotatsu}` | `KOTATSU_STORAGE_POOLS=main=/mnt/main/kotatsu` |

環境変数では、一覧と対応の要素をカンマで区切ってください。
対応の要素は「キー=値」の形で書きます。

### 秘密情報

下のテーブルで「秘密」とした項目は、ファイルからも読み込めます。
環境変数の名前の末尾に`_FILE`を付け、値にファイルのパスを渡してください。
DockerのsecretsやKubernetesのSecretをマウントしたファイルを、そのまま使えます。

```bash
KOTATSU_AUTH_SECRET_KEY_FILE=/run/secrets/secret_key
```

ファイルの末尾の改行は無視します。
同じ項目に、`_FILE`の付いた環境変数と付いていない環境変数の両方を渡すと、Kotatsuは起動しません。

秘密情報の値は、ログやエラーメッセージに出しません。

## 項目

### time_zone

| YAML | 環境変数 | 既定値 | 内容 |
| --- | --- | --- | --- |
| `time_zone` | `KOTATSU_TIME_ZONE` | `Asia/Tokyo` | 表示のタイムゾーン |

IANAのタイムゾーンの名前（`Asia/Tokyo`など）で書きます。
番組表の放送日、ルールの曜日と時間帯、録画ファイルの名前、通知の文の時刻を、このタイムゾーンで決めます。
すべてのロールに、同じ値を渡してください。

### server

tenbanのHTTPサーバーの設定です。

| YAML | 環境変数 | 既定値 | 内容 |
| --- | --- | --- | --- |
| `server.listen` | `KOTATSU_SERVER_LISTEN` | `:8080` | 待ち受けアドレス |
| `server.allowed_private_networks` | `KOTATSU_SERVER_ALLOWED_PRIVATE_NETWORKS` | 家の中のプライベートアドレス | 接続を受け付ける、家の中の送信元のネットワーク |
| `server.allowed_external_networks` | `KOTATSU_SERVER_ALLOWED_EXTERNAL_NETWORKS` | なし | 接続を受け付ける、家の外の送信元のネットワーク（危険を伴う設定） |
| `server.trusted_proxies` | `KOTATSU_SERVER_TRUSTED_PROXIES` | なし | `X-Forwarded-For`を信頼するリバースプロキシのネットワーク |
| `server.client_ip_header` | `KOTATSU_SERVER_CLIENT_IP_HEADER` | `X-Forwarded-For` | 信頼済みのプロキシから届いたリクエストで、送信元を読むヘッダー（`X-Forwarded-For`か`X-Real-IP`） |
| `server.allowed_hosts` | `KOTATSU_SERVER_ALLOWED_HOSTS` | なし | 受け付ける`Host`のホスト名。空ならどれも受け付ける |
| `server.advertise_host` | `KOTATSU_SERVER_ADVERTISE_HOST` | なし | ほかのインスタンスからこのインスタンスに届くホスト |
| `server.persisted_queries_path` | `KOTATSU_SERVER_PERSISTED_QUERIES_PATH` | なし | 画面のGraphQLのクエリの対応表のファイル。開発用で、運用では設定しません |

`server.allowed_private_networks`、`server.allowed_external_networks`、`server.trusted_proxies`には、CIDRかIPアドレスを書きます。

接続を受け付ける送信元は、家の中のネットワークと、家の外のネットワークの2つの項目に分けて書きます（#1759）。Kotatsuは、両方を合わせた範囲から受け付けます。

`server.allowed_private_networks`は、家の中のプライベートアドレスです。既定値は、次のネットワークのすべてです。

- RFC 1918のプライベートアドレス（`10.0.0.0/8`、`172.16.0.0/12`、`192.168.0.0/16`）
- ループバック（`127.0.0.0/8`、`::1/128`）
- IPv6のユニークローカルアドレス（`fc00::/7`）とリンクローカルアドレス（`fe80::/10`）

家の中で受け付ける範囲を狭めるとき（ゲスト用のWi-FiやIoTの機器のセグメントを外すなど）は、この項目を書き換えます。上の範囲の外は書けません。

`server.allowed_external_networks`は、家の外のネットワークです。既定は空です。インターネットやTailscaleから受け付けるのは、家の外からKotatsuに届くようにする、危険を伴う設定です。書き間違いや、意味を知らずに広げてしまうことを防ぐため、家の中の範囲とは別の項目に書きます。家の中の範囲は書けません。

インターネットからの接続を受け付けるときは、`server.allowed_external_networks`に`0.0.0.0/0`と`::/0`を書いてください。

Tailscaleが使う`100.64.0.0/10`は、既定では受け付けません（#1758）。この範囲は、tailnetを共有した相手や、同じISPのCGNAT（RFC 6598の共有アドレス空間）の中からも届くためです。Tailscale経由で使うときは、`server.allowed_external_networks`に書いてください。家の中の範囲は、書き直さなくてもそのまま受け付けます。

```yaml
server:
  allowed_external_networks:
    - 100.64.0.0/10
```

環境変数なら、`KOTATSU_SERVER_ALLOWED_EXTERNAL_NETWORKS=100.64.0.0/10`です。

`server.allowed_hosts`には、ブラウザでKotatsuを開くときのホスト名を、ポートを付けずに書きます（例：`tv.example.com,kotatsu.local`）。
DNSリバインディングで、外部のサイトのホスト名から届いたリクエストを拒みます。
IPアドレスと`localhost`は、書かなくてもいつも受け付けます。
信頼済みのプロキシが`X-Forwarded-Host`に値を追記する構成（Apacheのmod_proxyの既定など）では、並んだホスト名をすべて確認します。プロキシを2段重ねて、それぞれが追記するときは、どのプロキシが追記するホスト名も書いてください。
空なら、どのホスト名も受け付けます。

`server.trusted_proxies`に含まれない送信元から`X-Forwarded-For`が届くと、Kotatsuはエラーを返します。
リバースプロキシを通すときは、そのアドレスを足してください。

`server.client_ip_header`が`X-Forwarded-For`のときは、`X-Forwarded-For`を右から読み、信頼済みのプロキシを飛ばした最初のアドレスを送信元にします。
`X-Forwarded-For`が無いときだけ、`X-Real-IP`を読みます。
プロキシが`X-Forwarded-For`を設定し直さないと、送信元が書いた値がそのまま届き、接続元の制限をすり抜けられます。
nginxでは、`X-Real-IP`だけでなく`X-Forwarded-For`も設定してください。

```nginx
proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
proxy_set_header X-Forwarded-Proto $scheme;
proxy_set_header X-Forwarded-Host $host;
```

ライブ視聴の実況のコメントは、WebSocket（`/internal/media/jikkyo/{channel}/ws`）で届きます。
nginxでは、WebSocketの接続も通るように設定してください。
`$connection_upgrade`は、`http`のブロックの`map $http_upgrade $connection_upgrade { default upgrade; '' close; }`で定義します。

```nginx
proxy_http_version 1.1;
proxy_set_header Upgrade $http_upgrade;
proxy_set_header Connection $connection_upgrade;
```

プロキシが`X-Real-IP`だけを設定するなら、`server.client_ip_header`を`X-Real-IP`にします。
このときは`X-Forwarded-For`を読まず、`X-Real-IP`の値を送信元にします。

`server.advertise_host`は、ロールを別のプロセスに分けたときに使います。
tenbanは、ライブ視聴と録画の配信を、別のプロセスのkyusuにプロキシします。
kyusuがこのホストをDBのインスタンスの一覧に登録し、tenbanはその一覧から中継先を決めます。
空のときは、待ち受けアドレスのホストを使います。
全アドレスで待ち受けているときは、ホスト名を使います。
Kubernetesではホスト名でPodに届かないので、PodのIPを渡してください。
Helm Chartは、この値に自動でPodのIPを入れます。

### metrics

| YAML | 環境変数 | 既定値 | 内容 |
| --- | --- | --- | --- |
| `metrics.listen` | `KOTATSU_METRICS_LISTEN` | `127.0.0.1:9090` | `/metrics`の待ち受けアドレス |
| `metrics.pprof` | `KOTATSU_METRICS_PPROF` | `false` | `true`なら、`metrics.listen`のアドレスで`/debug/pprof/`も返す。認証をかけないので、待ち受けを外に出している構成では有効にしない |

`/metrics`は、APIとは別のアドレスで公開します。
既定では同じホストからしか読めません。認証も送信元の制限もかけないので、ほかのホストから読むときだけ、`:9090`のように全アドレスで待ち受けるよう設定し、ファイアウォールなどで読める相手を絞ってください。
コンテナで動かすときは、ループバックではコンテナの外から届かないので、`:9090`を設定してください。Helm Chartは`:9090`を設定します。

`server.allowed_hosts`を設定すると、`/metrics`でも、一覧にないホスト名へのリクエストを拒否します。Prometheusがホスト名で読むときは、そのホスト名も`server.allowed_hosts`に足してください。
`metrics.listen`がループバックのときは、`server.allowed_hosts`が空でも、IPアドレスと`localhost`のほかのホスト名を拒否します。

### database

| YAML | 環境変数 | 既定値 | 内容 |
| --- | --- | --- | --- |
| `database.url` | `KOTATSU_DATABASE_URL` | なし（必須、秘密） | PostgreSQLの接続先 |
| `database.pooler` | `KOTATSU_DATABASE_POOLER` | `false` | PgBouncerなどのトランザクションプーリングを経由するかどうか |

`database.url`の形式は、`postgres://user:password@host:5432/kotatsu`です。

`database.pooler`を`true`にすると、KotatsuはPostgreSQLの`LISTEN`を使いません。
変更の通知とジョブの取得を、ポーリングだけで行います。

### telemetry

| YAML | 環境変数 | 既定値 | 内容 |
| --- | --- | --- | --- |
| `telemetry.otlp_endpoint` | `KOTATSU_TELEMETRY_OTLP_ENDPOINT` | なし | トレースを送るOTLP/HTTPの送信先 |
| `telemetry.otlp_metrics_endpoint` | `KOTATSU_TELEMETRY_OTLP_METRICS_ENDPOINT` | なし | メトリクスを送るOTLPの送信先。空なら送らない |
| `telemetry.otlp_metrics_protocol` | `KOTATSU_TELEMETRY_OTLP_METRICS_PROTOCOL` | `grpc` | メトリクスの送り方（`grpc`か`http/protobuf`） |
| `telemetry.otlp_metrics_headers` | `KOTATSU_TELEMETRY_OTLP_METRICS_HEADERS` | なし（秘密） | 送るたびに付けるヘッダー。`名前=値`をカンマでつなぐ |
| `telemetry.otlp_metrics_interval_seconds` | `KOTATSU_TELEMETRY_OTLP_METRICS_INTERVAL_SECONDS` | `60` | メトリクスを送る間隔（秒） |
| `telemetry.otlp_metrics_exclude` | `KOTATSU_TELEMETRY_OTLP_METRICS_EXCLUDE` | なし | 送らないメトリクスの名前のパターン（例：`go_*`）。`/metrics`には影響しない |

`http://collector:4318`のように、ベースのURLを書きます。
トレースの送り先は、末尾に`/v1/traces`を付けたURLです。
空のときは、トレースを送りません。

トレースで送るのは、HTTPのリクエストごとのメソッド、ステータス、所要時間、パスです。
視聴者のIPアドレスとUser-Agentは送りません。
パスは先頭の2つのセグメントだけを残し、後ろのセグメントと数字を含むセグメントは`:id`にまとめます。

### storage

| YAML | 環境変数 | 既定値 | 内容 |
| --- | --- | --- | --- |
| `storage.pools` | `KOTATSU_STORAGE_POOLS` | なし | プールのIDから、マウント先のディレクトリへの対応 |
| `storage.data_dir` | `KOTATSU_STORAGE_DATA_DIR` | なし（プール、タイムシフト用のディレクトリ、ライブラリのどれかを設定するなら必須） | 録画の生成ファイル（インデックス、代表画像、プレビュー画像）を置くデータディレクトリの絶対パス |
| `storage.timeshift_dir` | `KOTATSU_STORAGE_TIMESHIFT_DIR` | なし（タイムシフトを使わない） | タイムシフトのチャンクを書くディレクトリの絶対パス。プール、データディレクトリ、ライブラリと重なるパスは指定できません。録るmikan、保持時間を過ぎたチャンクを破棄するnekonote、再生するtenbanとkyusuに、同じディレクトリをマウントします |
| `storage.libraries` | `KOTATSU_STORAGE_LIBRARIES` | なし | 録画として登録していないTSを、ファイラーで選んで再生してよいフォルダ（ライブラリ）の、名前からディレクトリへの対応 |

プールは、録画を保存するディレクトリです。
複数のディスクを、別々のプールとして登録できます。

```yaml
storage:
  pools:
    main: /mnt/main/kotatsu
    sub: /mnt/sub/kotatsu
```

```bash
KOTATSU_STORAGE_POOLS=main=/mnt/main/kotatsu,sub=/mnt/sub/kotatsu
```

プールには、ディスクのマウントポイント（例の`/mnt/main`）そのものではなく、その中のディレクトリを指定してください。
マウントポイントそのものだと、ディスクがマウントされていないときも空のディレクトリが残るので、Kotatsuは親のファイルシステムの容量を計測し、そこに録画を書いてしまいます。
中のディレクトリなら、マウントされていないときはパスがないので、Kotatsuはそのプールを測れず、書き込み先にも選びません。

コンテナに渡すときも、ないディレクトリを作らせないでください。
Docker Composeでは、短い書き方（`/mnt/main/kotatsu:/recordings`）はホストにないディレクトリを作るので、長い書き方で`create_host_path: false`にします。

```yaml
volumes:
  - type: bind
    source: /mnt/main/kotatsu
    target: /recordings
    bind:
      create_host_path: false
```

KubernetesのhostPathでは、`type: Directory`にします。

Windowsでは、ドライブ文字から書きます（`KOTATSU_STORAGE_POOLS=main=D:\rec`）。
YAMLでは、二重引用符で囲むと`\`がエスケープになるので、引用符なしか一重引用符で書いてください（`main: 'D:\rec'`）。

DBには、録画のパスを「プールのID」と「プールの中の相対パス」で記録します。
そのため、ロールごとにマウント先が違っていても構いません。

同じプールは、録画を書くmikan、配信するtenbanとkyusu、解析するnekonoteのすべてにマウントしてください。

データディレクトリには、録画のセグメントごとに、セグメントのファイルのIDの名前でディレクトリを作り、インデックスや画像を置きます。
生成ファイルはDBに記録せず、録画の名前を付け直しても動きません。
データディレクトリも、プールと同じロールのすべてにマウントしてください。

プールの優先順位と、残しておく空き容量は、DBに保存し、KotatsuのAPIから変えます。

ライブラリは、録画として登録していないTS（ほかの録画ソフトで録ったファイルや、バックアップしたファイル）を、インポートせずにそのまま再生してよいフォルダです（[設計書 5.8](spec.v1.md#58-ライブラリのファイルの再生)）。
保存先プールは、ここに書かなくてもライブラリとして見せます。
ほかのフォルダを、プールと同じく「名前=パス」で足します。

```yaml
storage:
  libraries:
    old: /mnt/old-recorder/ts
    backup: /mnt/backup/ts
```

```bash
KOTATSU_STORAGE_LIBRARIES=old=/mnt/old-recorder/ts,backup=/mnt/backup/ts
```

名前には、プールのIDと同じく英小文字、数字、`-`、`_`を使い、プールのIDと同じ名前は付けられません。
パスは絶対パスで書き、データディレクトリかタイムシフト用のディレクトリと重なるものは書けません。
シークのインデックスをデータディレクトリの`libraries/`に置くので、ライブラリを設定するならデータディレクトリも要ります。
Google Driveの動画のCMを局ロゴで見分ける間は、動画をデータディレクトリに一時的に保存します。空き容量が足りなければ保存せず、読むたびにダウンロードします。
ライブラリは、再生するtenbanとkyusuと、代表画像とシークバー用のプレビュー画像を作り、CMの区間を見分け、字幕を自動生成するnekonoteにマウントしてください。読むだけなので、読み取り専用でマウントできます。
ライブラリの中のファイルは、録画と同じく、ログインした家族全員が見られます。

### tuner

| YAML | 環境変数 | 既定値 | 内容 |
| --- | --- | --- | --- |
| `tuner.kind` | `KOTATSU_TUNER_KIND` | `mirakurun` | チューナーサーバーの種類。`mirakurun`（Mirakurun、mirakc、Mahiron）か`edcb` |
| `tuner.url` | `KOTATSU_TUNER_URL` | なし（秘密） | チューナーサーバーのURL（`mirakurun`のとき） |
| `tuner.edcb.address` | `KOTATSU_TUNER_EDCB_ADDRESS` | なし | EpgTimerSrvのTCPの待ち受け（`edcb`のとき） |
| `tuner.edcb.network_tv_id_start` | `KOTATSU_TUNER_EDCB_NETWORK_TV_ID_START` | `1000` | Kotatsuが使うNetworkTVのIDの始まり（`edcb`のとき） |
| `tuner.edcb.network_tv_id_count` | `KOTATSU_TUNER_EDCB_NETWORK_TV_ID_COUNT` | `32` | Kotatsuが使うNetworkTVのIDの数（`edcb`のとき） |
| `tuner.edcb.bon_drivers` | `KOTATSU_TUNER_EDCB_BON_DRIVERS` | なし（すべて） | Kotatsuがライブと録画に使うBonDriverの名前の一覧（`edcb`のとき）。環境変数ではカンマで区切ります |

`tuner.url`は、`http://mirakurun:40772/`のように書きます。
BASIC認証が要るときは、URLに資格情報を含めてください。
空のときは、nekoが番組表を同期しません。

`tuner.kind`に`edcb`を選ぶときは、`tuner.url`を空にし、`tuner.edcb.address`に`192.168.1.10:4510`のように書きます。ポートを省けば4510です。
NetworkTVのIDは、EpgTimerSrvに接続するほかのクライアント（KonomiTVは500から）と重ならない範囲にしてください。
`tuner.edcb.bon_drivers`には、EpgTimerSrv.iniの`[TVTEST]`に並べたBonDriverの名前（`BonDriver_mirakc.dll`など）を書きます。NetworkTVは、そこに並べたBonDriverしか使いませんが、EpgTimerSrvはその一覧を返さないためです。大文字と小文字は区別しません。空なら、すべてのチューナーを使えるとみなします。
EDCBを選ぶと、録画、タイムシフト、ライブ視聴も、EDCBのNetworkTVで受け取ります（#1533）。NetworkTVのIDは、指定した範囲から、Kotatsuのインスタンスどうしでぶつからないように割り当てます。1つのプロセスの中では、同じサービスのストリームを1本のNetworkTVで分け合います。ロールを分けた構成で`kotatsu nabe`を動かすと、ほかのロールは、ストリームをnabeから受け取ります（#1535）。nabeと、nabeから受け取るロールには、同じ`auth.secret_key`が要ります。

### auth

| YAML | 環境変数 | 既定値 | 内容 |
| --- | --- | --- | --- |
| `auth.secret_key` | `KOTATSU_AUTH_SECRET_KEY` | なし（秘密） | アプリの秘密キー |
| `auth.hibp.url` | `KOTATSU_AUTH_HIBP_URL` | `https://api.pwnedpasswords.com` | Pwned PasswordsのAPI。検証用のサーバーへ向け直すときだけ使います |

`auth.secret_key`には、32バイト以上のランダムな文字列を渡します。
`openssl rand -base64 48`の出力を使ってください。
tenban、nekonote、kyusuと、EDCBを使うnabeは、これがないと起動しません。
ロールを別のプロセスに分けるときは、すべてのプロセスに同じ秘密キーを渡してください。

Kotatsuは、TOTPの秘密キーやWebhookの署名用の秘密キーを、この秘密キーで暗号化してDBに保存します。
秘密キーを変えたりなくしたりすると、暗号化した値を読めなくなります。
その場合は、TOTPとWeb Pushの設定し直し、Webhookの作り直し、外部の連携のやり直し（Annict、AniList、Simkl、Googleのアプリの登録とアカウントの連携、AnnictとTMDBのトークンの登録）が必要です。
Web Pushは、`kotatsu admin reset-web-push`で復号できなくなったキーを消してから、端末ごとに有効にし直します（[operations.md](operations.md#ほかの手段)）。

Have I Been Pwnedに照会するかどうかは、連携の画面（`/admin/integrations`）で決めます。
照会には、パスワードのハッシュの先頭5文字だけを送ります。

### auth.oidc

OpenID ConnectのIdPでログインするための設定です。
`auth.oidc.issuer`が空のときは、OIDCでのログインを受け付けません。

| YAML | 環境変数 | 既定値 | 内容 |
| --- | --- | --- | --- |
| `auth.oidc.issuer` | `KOTATSU_AUTH_OIDC_ISSUER` | なし | IdPのissuerのURL |
| `auth.oidc.client_id` | `KOTATSU_AUTH_OIDC_CLIENT_ID` | なし | クライアントID |
| `auth.oidc.client_secret` | `KOTATSU_AUTH_OIDC_CLIENT_SECRET` | なし（秘密） | クライアントシークレット |
| `auth.oidc.redirect_url` | `KOTATSU_AUTH_OIDC_REDIRECT_URL` | 接続したオリジン＋`/internal/auth/oidc/callback` | IdPに登録したリダイレクトURI |
| `auth.oidc.scopes` | `KOTATSU_AUTH_OIDC_SCOPES` | `openid`、`profile`、`email` | IdPに求めるスコープ |
| `auth.oidc.display_name` | `KOTATSU_AUTH_OIDC_DISPLAY_NAME` | `OIDC` | ログイン画面のボタンに出すIdPの名前 |
| `auth.oidc.username_claim` | `KOTATSU_AUTH_OIDC_USERNAME_CLAIM` | `preferred_username` | 自動で作るユーザーのユーザー名にするclaim |

Kotatsuは、issuerの`/.well-known/openid-configuration`からエンドポイントを取得します。
`auth.oidc.scopes`には、`openid`を必ず含めてください。

自動作成を使わないときは、管理者があらかじめユーザーを作り、IdPのsubjectと紐付けておきます。

```bash
kotatsu user link-oidc <ユーザー名> <subject>
```

### auth.oidc.auto_create

OIDCで初めてログインしたユーザーを、自動で作るための設定です。

| YAML | 環境変数 | 既定値 | 内容 |
| --- | --- | --- | --- |
| `auth.oidc.auto_create.enabled` | `KOTATSU_AUTH_OIDC_AUTO_CREATE_ENABLED` | `false` | 自動で作るかどうか |
| `auth.oidc.auto_create.groups_claim` | `KOTATSU_AUTH_OIDC_AUTO_CREATE_GROUPS_CLAIM` | `groups` | ユーザーのグループを入れたclaim |
| `auth.oidc.auto_create.admin_groups` | `KOTATSU_AUTH_OIDC_AUTO_CREATE_ADMIN_GROUPS` | なし | 管理者にするグループ |
| `auth.oidc.auto_create.member_groups` | `KOTATSU_AUTH_OIDC_AUTO_CREATE_MEMBER_GROUPS` | なし | メンバーにするグループ |
| `auth.oidc.auto_create.viewer_groups` | `KOTATSU_AUTH_OIDC_AUTO_CREATE_VIEWER_GROUPS` | なし | 視聴者にするグループ |

有効にしても、Kotatsuが作るのは、3つのグループの一覧のどれかに属するユーザーだけです。
グループのclaimには、文字列の配列か、1つの文字列を入れてください。

ロールは、属するグループの中で最も強いものにします。
ロールを決めるのはユーザーを作るときだけで、後のログインでは変えません。

### captions

nekonoteが、録画の音声から字幕を自動生成するときの設定です（#1682）。
生成には[whisper.cpp](https://github.com/ggml-org/whisper.cpp)の`whisper-cli`とモデルを使います。`whisper-cli`は`-ffmpeg`のイメージに入っています。モデルは、録画の既定値の画面（`/admin/recording`）からダウンロードします（[セットアップ](setup.md#字幕の自動生成)）。
画面からダウンロードしたモデルは、下のテーブルの既定の場所に置きます。`whisper_model`や`vad_model`で場所を書くと、そちらを読み、画面から置いたモデルは使いません。画面にもその旨を出します。画面はtenbanの設定で判断するので、tenbanとnekonoteには同じ設定を渡してください。
生成するかどうかは、録画の既定値の画面（`/admin/recording`）と、ルールと予約で選びます。`whisper-cli`に使わせるスレッドの数も、同じ画面で決めます。
ここに残したのは、nekonoteのファイルシステムのパスだけです。ロールごとに違いうるので、画面ではなく設定で渡します。

| YAML | 環境変数 | 既定値 | 内容 |
| --- | --- | --- | --- |
| `captions.whisper_command` | `KOTATSU_CAPTIONS_WHISPER_COMMAND` | PATHの`whisper-cli`（`-ffmpeg`のイメージに入っている） | `whisper-cli`のパス |
| `captions.whisper_model` | `KOTATSU_CAPTIONS_WHISPER_MODEL` | データディレクトリの`whisper/ggml-model.bin` | モデル（ggmlの形式）のパス |
| `captions.vad_command` | `KOTATSU_CAPTIONS_VAD_COMMAND` | PATHの`whisper-vad-speech-segments`（`-ffmpeg`のイメージに入っている） | 字幕の時刻を声に合わせるVADのコマンドのパス（任意） |
| `captions.vad_model` | `KOTATSU_CAPTIONS_VAD_MODEL` | データディレクトリの`whisper/ggml-silero-vad.bin` | Silero VADのモデル（ggmlの形式）のパス（任意） |

`whisper-cli`とモデルは、ジョブごとに探します。置き直したら、nekonoteを再起動しなくても、次のジョブから使えます。
データディレクトリの下に置いたコマンドとモデルは、保存先の画面の「DBにないファイル」に出しません。これもtenbanの設定で判断します。
音声を取り出した一時ファイル（1時間の録画で約115 MB）は、`kyusu.work_dir`（空ならOSの一時ディレクトリ）に置き、ジョブを終えたら消します。

### kyusu

kyusuが、ライブ視聴と録画の再生のために、サーバー側でトランスコードするときの設定です。

| YAML | 環境変数 | 既定値 | 内容 |
| --- | --- | --- | --- |
| `kyusu.encoder` | `KOTATSU_KYUSU_ENCODER` | `x264` | 映像のエンコーダー |
| `kyusu.vaapi_device` | `KOTATSU_KYUSU_VAAPI_DEVICE` | `/dev/dri/renderD128` | VAAPIとQSVで使うデバイス。QSVでも、映像の復号と縮小はVAAPIでします |
| `kyusu.work_dir` | `KOTATSU_KYUSU_WORK_DIR` | OSの一時ディレクトリ | HLSのセグメントと、NVENCで使うCUDAのキャッシュを置くディレクトリ |

`kyusu.encoder`には、次のどれかを書きます。

| 値 | エンコーダー |
| --- | --- |
| `x264` | ソフトウェアのx264（HEVCではx265）。GPUがなくても動く |
| `vaapi` | VAAPI（IntelとAMDのGPU） |
| `qsv` | Intel Quick Sync Video |
| `nvenc` | NVIDIA NVENC |

`nvenc`では、FFmpegに`bwdif_cuda`と`scale_cuda`のフィルターが要ります。
`-ffmpeg`のイメージには入っています。
自分で用意したFFmpegを使うときは、`ffmpeg -filters`の出力に2つともあるかを確認してください。

KubernetesでPodを動かすときは、`kyusu.work_dir`にemptyDirのパスを渡してください。

`kyusu.work_dir`が空のときは、OSの一時ディレクトリの下の`kotatsu-kyusu`を使います。
このディレクトリが既にあり、Kotatsuのユーザーの持ち物でないか、ほかのユーザーが書けるときは、使わずに警告をログに残し、OSの一時ディレクトリの下に新しく作ったディレクトリを使います。
警告が出たら、`kyusu.work_dir`を設定するか、そのディレクトリを消してください。

### anime_linking

アニメの番組と作品を結びつける連携の設定です。
連携するかどうかは、管理者が連携の画面で決めます。

| YAML | 環境変数 | 既定値 | 内容 |
| --- | --- | --- | --- |
| `anime_linking.arm_url` | `KOTATSU_ANIME_LINKING_ARM_URL` | なし（秘密） | 作品IDの対応を取り込む、[arm](https://github.com/kawaiioverflow/arm)の`arm.json`と同じ形のJSONのURL |

空のときは、armの`arm.json`を取り込みます。
自分で作った対応を、公開しない場所に置いて取り込むときに設定します。
認証が要るときは、URLに資格情報を含めてください。
取り込めなかった理由にはURLを書かず、取り込み元の名前（`arm`）だけを書きます。

### anime_records

見たアニメを記録する先の設定です（[設計書 3.8](spec.v1.md#38-アニメの番組と作品の結びつき)）。
どの記録先と連携するかは、管理者が連携の画面（`/admin/integrations`）で決めます。

| YAML | 環境変数 | 既定値 | 内容 |
| --- | --- | --- | --- |
| `anime_records.annict_url` | `KOTATSU_ANIME_RECORDS_ANNICT_URL` | なし（`https://annict.com`と`https://api.annict.com`） | Annictの画面とAPIを向ける先のオリジン |
| `anime_records.anilist_url` | `KOTATSU_ANIME_RECORDS_ANILIST_URL` | なし（`https://anilist.co`と`https://graphql.anilist.co`） | AniListの画面とAPIを向ける先のオリジン |
| `anime_records.jikan_url` | `KOTATSU_ANIME_RECORDS_JIKAN_URL` | なし（`https://api.jikan.moe/v4`） | Jikan（MyAnimeListの非公式のAPI）を向ける先のURL |

どれも、本物の記録先の代わりに検証用のサーバーへ向けるときだけ設定してください。

### tmdb

ドラマの番組を、TMDBの作品とエピソードに結びつける連携の設定です（[設計書 3.9](spec.v1.md#39-ドラマの番組と作品の結びつき)）。
連携するかどうかと、TMDBのAPIの読み取りアクセストークン（API Read Access Token）は、管理者が連携の画面（`/admin/integrations`）で決めます。
設定ファイルと環境変数では渡しません。

| YAML | 環境変数 | 既定値 | 内容 |
| --- | --- | --- | --- |
| `tmdb.url` | `KOTATSU_TMDB_URL` | `https://api.themoviedb.org` | TMDBのAPIを向ける先のオリジン |

`tmdb.url`は、本物のAPIの代わりに検証用のサーバーへ向けるときだけ設定してください。

### simkl

見たドラマをSimklに記録し、Simklのウォッチリストを取り込む連携の設定です（[設計書 3.9](spec.v1.md#39-ドラマの番組と作品の結びつき)、#1649）。
TMDBとの連携を有効にしている間だけ使えます。
Simklのアプリのクライアント IDとシークレットは、管理者が連携の画面（`/admin/integrations`）で登録します。
設定ファイルと環境変数では渡しません。

| YAML | 環境変数 | 既定値 | 内容 |
| --- | --- | --- | --- |
| `simkl.url` | `KOTATSU_SIMKL_URL` | `https://simkl.com`と`https://api.simkl.com` | Simklの画面とAPIを向ける先のオリジン |

`simkl.url`を設定すると、認可の画面もAPIも、そのオリジンへ向けます。
本物のSimklの代わりに、検証用のサーバー（`backend/internal/cmd/fakesimkl`）へ向けるときだけ設定してください。

### google

Google Driveを、ライブラリとして接続する連携の設定です（[設計書 5.8](spec.v1.md#google-drive)）。
GoogleのOAuthクライアントのクライアントIDとシークレット、接続は、管理者が連携の画面（`/admin/integrations`）で決めます。
設定ファイルと環境変数では渡しません。
Google CloudでOAuthクライアント（ウェブアプリケーション）を作るときは、承認済みのリダイレクトURIに`<Kotatsuの公開URL>/internal/auth/google/callback`を入れてください。連携の画面にも出します。

| YAML | 環境変数 | 既定値 | 内容 |
| --- | --- | --- | --- |
| `google.url` | `KOTATSU_GOOGLE_URL` | なし（`https://accounts.google.com`、`https://oauth2.googleapis.com`、`https://www.googleapis.com`） | Googleの認可の画面、トークンのAPI、Drive APIを向ける先のオリジン |

`google.url`は、本物のGoogleの代わりに検証用のサーバー（`backend/internal/cmd/fakegoogle`）へ向けるときだけ設定してください。
Driveを読むtenban、kyusu、nekonoteは、Googleへ通信できる必要があります。

### update_check

新しいリリースが出たことを管理者に通知する設定です（[設計書 11.1](spec.v1.md#111-配布物)）。

| YAML | 環境変数 | 既定値 | 内容 |
| --- | --- | --- | --- |
| `update_check.enabled` | `KOTATSU_UPDATE_CHECK_ENABLED` | `false` | `true`なら、tenbanが1日に1回、GitHubのAPIで最新のリリースを確認し、動いているバージョンより新しければ管理者に通知する |

### backup

nekonoteが定期のバックアップを出力する先です（[設計書 11.4](spec.v1.md#114-バックアップと更新)）。
暗号化する公開鍵、バックアップの間隔、残す世代の数は、管理者がバックアップの画面（`/admin/backup`）で決めます。

| YAML | 環境変数 | 既定値 | 内容 |
| --- | --- | --- | --- |
| `backup.dir` | `KOTATSU_BACKUP_DIR` | なし | 定期のバックアップを出力するディレクトリ。絶対パスで書きます |

nekonoteで設定し、そのディレクトリをnekonoteにマウントしてください。
ロールを分けて動かすときは、どのnekonoteでもバックアップすることがあるので、すべてのnekonoteで同じディレクトリを指してください。
データディレクトリ、タイムシフトのディレクトリ、プールと同じか、その中か、その親のディレクトリは指定できません。
空のまま画面で公開鍵を登録すると、バックアップできずに、失敗として画面に出ます。
