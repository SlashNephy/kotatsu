# 運用

Kotatsuを動かし続けるときの、バックアップ、更新、監視の手順です。
起動までの手順は[セットアップ](setup.md)を見てください。

## バックアップ

Kotatsuは、DBとキャプチャの画像を、1つの暗号化したファイルに書き出せます（`kotatsu admin backup`）。
戻すときは、空のDBに`kotatsu admin restore`で流し込みます。
録画ファイルは扱わないので、別の手段でコピーしてください。

| 対象 | 内容 | 手段 |
| --- | --- | --- |
| DB | ユーザー、ルール、予約、録画の一覧と履歴、過去の番組、視聴の記録、設定 | `kotatsu admin backup` |
| キャプチャの画像 | データディレクトリの`captures/` | `kotatsu admin backup` |
| アプリの秘密キー | `auth.secret_key`の値 | `kotatsu admin backup` |
| 録画ファイル | プールの録画 | ファイルのコピー、NASの機能、スナップショット |

`kotatsu admin backup`は、次のものを含めません。

- 番組表：戻した後に、チューナーサーバーから再取得します。
- ログインしたセッション：戻した後は、全員がログインし直します。
- 後処理などのジョブ：戻した後に、要るものはまた入ります。
- データディレクトリの生成ファイル（シーク用のインデックス、サムネイル、シークバー用のプレビュー画像）：`kotatsu admin reanalyze`で作り直せます（次のセクション）。

### 暗号鍵を作る

バックアップは、[age](https://age-encryption.org/)の公開鍵で暗号化します。
読むには、組になる秘密鍵が要ります。
秘密鍵は、Kotatsuを動かすマシンとは別の場所（手元のPCやパスワードマネージャー）に置いてください。
サーバーには公開鍵だけを置くので、サーバーが漏れても、バックアップは読めません。

ageは、多くのパッケージマネージャーで入れられます（`brew install age`、`apt install age`など）。
`age-keygen`で暗号鍵を作ると、秘密鍵をファイルに書き、公開鍵（`age1pq1`で始まる、2000字ほどの文字列）を表示します。

```bash
age-keygen -o kotatsu-backup-key.txt
# Public key: age1pq1...
```

`age1pq1`で始まる公開鍵は、量子計算機に耐える方式（ML-KEMとX25519の組み合わせ）で暗号化します。
age 1.4以降の`age-keygen`は、既定でこの公開鍵を作ります。
age 1.3.2では、`age-keygen -pq`で作ります。
`age1`の後に`pq1`が続かない公開鍵（X25519だけの方式）も使えますが、今のうちに複製して保存されたバックアップは、量子計算機ができると読めるようになります。
バックアップを別のマシンやクラウドストレージにコピーするなら（[外へコピーする](#外へコピーする)）、`age1pq1`の公開鍵を使ってください。

秘密鍵をなくすと、バックアップを戻せません。
秘密鍵のファイルは、なくさないよう2か所以上に残してください。

### 手動でバックアップする

データディレクトリをマウントしたロールで、公開鍵を渡して実行します。
`--recipient`は、何回でも渡せます。どれか1つの秘密鍵があれば読めます。

```bash
kotatsu admin backup --output /backups/kotatsu-20261117.age --recipient age1pq1...
```

Docker Composeの例では、`kotatsu`のコンテナで実行します。
出力先は、コンテナにマウントしたディレクトリ（例では`/data`）にしてください。

```bash
docker compose exec kotatsu kotatsu admin backup --output /data/kotatsu-20261117.age --recipient age1pq1...
```

Kubernetesでは、データディレクトリをマウントしたPod（`deploy/kotatsu-all`、ロールを分けているときは`deploy/kotatsu-nekonote`）で実行します。

```bash
kubectl exec deploy/kotatsu-all -- kotatsu admin backup --output /data/kotatsu-20261117.age --recipient age1pq1...
```

出力するファイルは、持ち主だけが読める許可（0600）で作ります。
同じ名前のファイルがあれば、上書きせずに止まります。
バックアップする間も、録画や視聴は止めずに続けられます。
DBは1つのトランザクションの中で読むので、バックアップする間に変わっても、テーブルどうしは同じ時点のものになります。

### 定期にバックアップする

nekonoteに、定期にバックアップさせることもできます。

1. nekonoteの設定の`backup.dir`（`KOTATSU_BACKUP_DIR`）に、出力先のディレクトリを書き、そのディレクトリをnekonoteにマウントします（[設定](configuration.md#backup)）。
2. 管理者の「設定」→「バックアップ」（`/admin/backup`）で、公開鍵を登録します。
3. 同じ画面で、バックアップの間隔（既定は24時間）と、残す世代の数（既定は7）を決めます。

出力したファイルは`kotatsu-backup-20261117T030000Z.age`のような名前で、残す世代の数を超えると、古いものから消します。
最後のバックアップの結果は、同じ画面に出ます。「今すぐバックアップする」で、間隔を待たずにバックアップさせることもできます。
バックアップできなかったときは、理由を画面に出し、1時間後にバックアップし直します。

Docker Composeの例では、`compose.yaml`の`KOTATSU_BACKUP_DIR`と`./backups`の行のコメントを外し、`./backups`を作ってから起動し直します。

```bash
mkdir backups && sudo chown 65532:65532 backups
docker compose up -d
```

Helm Chartでは、`backup.volume`に出力先のvolumeを渡します。
allかnekonoteのPodにマウントし、`KOTATSU_BACKUP_DIR`を渡します。

```yaml
backup:
  volume:
    persistentVolumeClaim:
      claimName: kotatsu-backups
```

### 外へコピーする

Kotatsuは、出力先のディレクトリにだけ書きます。
同じディスクが壊れても戻せるよう、出力したファイルを、別のマシンやクラウドストレージへコピーしてください。
ファイルは暗号化してあるので、そのまま置いても中は読めません。

[rclone](https://rclone.org/)なら、たとえば次のコマンドをcronで1日ごとに動かします（`remote:`は、`rclone config`で作ったコピー先）。

```bash
rclone copy /srv/kotatsu/backups remote:kotatsu-backups --include 'kotatsu-backup-*.age'
```

`rclone copy`は、Kotatsuが古い世代を消しても、コピーした先のファイルを消しません。
コピーした先も同じ世代の数にそろえるなら、`rclone sync`を使います。
コピー先の古いファイルは、ストレージの機能（保持期間やライフサイクルの設定）で消すこともできます。

Kubernetesでは、同じvolumeをマウントしたCronJobでrcloneを動かせます。
rcloneの設定ファイル（`rclone.conf`）は、Secretにして渡します。
nekonoteとCronJobのPodが同じvolumeをマウントするので、ReadWriteManyのvolume（NFSなど）にするか、ReadWriteOnceなら両方を同じノードで動かしてください。

```yaml
apiVersion: batch/v1
kind: CronJob
metadata:
  name: kotatsu-backup-copy
spec:
  schedule: "30 4 * * *"
  jobTemplate:
    spec:
      template:
        spec:
          restartPolicy: OnFailure
          containers:
            - name: rclone
              image: rclone/rclone:<バージョン>
              args: ["copy", "/backups", "remote:kotatsu-backups", "--include", "kotatsu-backup-*.age", "--config", "/config/rclone.conf"]
              volumeMounts:
                - name: backups
                  mountPath: /backups
                  readOnly: true
                - name: config
                  mountPath: /config
                  readOnly: true
          volumes:
            - name: backups
              persistentVolumeClaim:
                claimName: kotatsu-backups
            - name: config
              secret:
                secretName: rclone-config
```

NASの同期の機能やスナップショットでコピーすることもできます。

### 戻す

戻す先は、空のDBにします。テーブルのあるDBには戻しません。
手順は次のとおりです。

1. 全ロールを止めます。
2. 空のDBを作ります。今のDBに戻すなら、DBを消して作り直します。
3. データディレクトリをマウントした環境で、秘密鍵のファイルを渡して`kotatsu admin restore`を実行します。
4. 各ロールを起動します。nekoが番組表を再取得します。全員がログインし直してください。

```bash
kotatsu admin restore --input kotatsu-20261117.age --identity kotatsu-backup-key.txt
```

Docker Composeの例では、次のように戻します。
バックアップと秘密鍵のファイルを、コンテナにマウントした`./data`に置いてから実行し、戻し終えたら秘密鍵のファイルを消します。
`--no-deps`を付けないと、先に`migrate`のサービスがスキーマを作り、DBが空でなくなります。

```bash
docker compose stop kotatsu
docker compose exec postgres dropdb -U kotatsu kotatsu
docker compose exec postgres createdb -U kotatsu kotatsu
docker compose run --rm --no-deps kotatsu admin restore --input /data/kotatsu-20261117.age --identity /data/kotatsu-backup-key.txt
rm data/kotatsu-backup-key.txt
docker compose up -d
```

途中で失敗すると（`the restore failed partway`）、戻す先のDBにテーブルが残ることがあり、そのままではやり直せません。
原因を取り除いてから、戻す先のDBを作り直し、もう一度実行します。

DBが空でないというエラー（`the database to restore into must be empty`）で止まったときは、DBを何も変えていません。
使っているDBを指しているかもしれないので、エラーに出たDBの名前を確認してください。
前に失敗した復元の残りだと分かっているときだけ、そのDBを作り直します。分からなければ消さずに、別の空のDBを作って戻します。

バックアップのアプリの秘密キーが、設定の`auth.secret_key`と違えば、何も変えずに止まります。
別のマシンに戻すときなど、秘密キーを設定し直すなら、`--secret-key-out`で秘密キーをファイルに書き出させ、その値を`auth.secret_key`に設定してから起動します。

```bash
kotatsu admin restore --input kotatsu-20261117.age --identity kotatsu-backup-key.txt --secret-key-out secret_key.txt
```

`kotatsu admin restore`は、バックアップを作ったときのスキーマのバージョンまでマイグレーションを当ててから流し込み、最後に最新のバージョンまで当てます。
古いバージョンのKotatsuで作ったバックアップも、新しいバージョンのKotatsuで戻せます。
新しいバージョンで作ったバックアップは、古いバージョンのKotatsuでは戻せません。

DBを古い時点に戻すと、プールのファイルと食い違います。
戻した後に録ったファイルは「DBにないファイル」として、戻した後に消した録画は「ファイルが見つからない録画」として、保存先の画面で探せます。
DBにないファイルは、`kotatsu import files`でインポートし直せます。

### ほかの手段

CloudNativePGのバックアップや`pg_dump`でDBを残すこともできます。
その場合は、アプリの秘密キーとキャプチャの画像を、別に残してください。
アプリの秘密キーをなくすと、DBを戻しても、暗号化して保存した値を読めません。
その場合は、全員のTOTPとWeb Pushの設定し直し、Webhookの作り直し、外部の連携のやり直し（Annict、AniList、Simkl、Googleのアプリの登録とアカウントの連携、AnnictとTMDBのトークンの登録）が必要です。

Web Pushのキーを復号できない間は、通知の設定の画面を開けません。次のコマンドで、キーと、全員の購読を消してください。
キーは次に使うときに作り直すので、その後で、通知を受け取る端末ごとにWeb Pushを有効にし直します。
今の秘密キーで復号できるときは、何も消しません。

```bash
kubectl exec deploy/kotatsu-all -- kotatsu admin reset-web-push
```

### 生成ファイルを作り直す

生成ファイルは、データディレクトリ（`storage.data_dir`）の、録画のセグメントのIDの名前のディレクトリに置きます。
シーク用のインデックス、サムネイル、シークバー用のプレビュー画像が入っています。
なくしても、録画の詳細の解析し直しと、サムネイルの作り直しで作り直せます。
多くの録画の生成ファイルをなくしたときは、プールとデータディレクトリをマウントしたロールで、`kotatsu admin reanalyze`を実行します。
インデックスか代表画像のない録画を探し、解析のジョブをまとめて入れます。解析が終われば、画像も作り直します。
新しく録った録画のジョブより後に回すので、録画の処理は遅れません。

```bash
kubectl exec deploy/kotatsu-all -- kotatsu admin reanalyze --dry-run
kubectl exec deploy/kotatsu-all -- kotatsu admin reanalyze
```

ロールを分けているときは、`deploy/kotatsu-nekonote`のように、プールをマウントしたロールで実行してください。

EPGStationからインポートした録画で、録画が途中で止まったファイルは、解析のときに途切れた区間を記録します（#2680）。
v2026.12.4までのバージョンでインポートした録画には、`--imported`を付けて実行すると記録できます。
生成ファイルがあっても、EPGStationからインポートした録画をすべて読み直すので、録画が多いと時間がかかります。

```bash
kubectl exec deploy/kotatsu-all -- kotatsu admin reanalyze --imported --dry-run
kubectl exec deploy/kotatsu-all -- kotatsu admin reanalyze --imported
```

### 字幕の文を取り出す

録画の字幕の文（放送のARIB字幕）は、録画を終えたときに取り出して、字幕の文で録画を探すのに使います。
取り出すジョブを足す前に録った録画には、字幕の文がありません。
それらの録画も探せるようにするには、`kotatsu admin extract-arib-captions`を実行します。
字幕の文を取り出していない録画を探し、取り出すジョブをまとめて入れます。
取り出し方を変えたバージョンに更新したときも、古いバージョンで取り出した録画を探して、取り出し直します。
新しく録った録画のジョブより後に回すので、録画の処理は遅れません。

```bash
kubectl exec deploy/kotatsu-all -- kotatsu admin extract-arib-captions --dry-run
kubectl exec deploy/kotatsu-all -- kotatsu admin extract-arib-captions
```

ジョブはnekonoteが動かすので、コマンドはDBにつながるどのロールで実行してもかまいません。

## 更新

更新する前に、[破壊的変更](breaking-changes.md)で、今のバージョンより後のバージョンに書いたことを読み、書いてある対処を済ませてください。

Kotatsuを更新するときは、新しいバージョンのバイナリで`kotatsu migrate`を実行してから、各ロールを起動し直します。
各ロールは起動時にDBのスキーマのバージョンを確認し、対応していないバージョンなら起動しません。

Docker Composeの例では、`migrate`のサービスが、起動の前にスキーマを更新します。

```bash
docker compose pull
docker compose up -d
```

Helm Chartでは、`helm upgrade`の前に、フックのJobがスキーマを更新します。

```bash
helm repo update
helm upgrade kotatsu kotatsu/kotatsu --version <バージョン> -f values.yaml
```

マイグレーションは、更新の間に新旧のバイナリが同時に動いても壊れない作りです。
そのため、ローリング更新をそのまま使えます。

### 録画を止めずに更新する

録画を書き込むmikanが1つだけのときは、更新の間、録画が途切れます。
新しいプロセスが起動すると、新しいセグメントで録画を再開します。
全ロールを1つのプロセスで動かす`all`の構成も、mikanは1つです。

更新の間も録画を途切れさせたくないときは、mikanを2つ以上動かしてください。
終了のシグナル（SIGTERM）を受けたmikanは、担当している録画を別のmikanに引き継ぎます。
別のmikanがストリームを開いたことを確認してから、自分のストリームを閉じます。
チューナーサーバーが同じチャンネルを相乗りさせるので、引き継ぎの間もチューナーは増えません。

Helm Chartで録画を止めずに更新するには、`mode: split`にします。
`split`の既定値では、mikanのレプリカは2つです。
mikanには、同時に止まるのを1つまでに抑えるPodDisruptionBudgetを付けています。
`terminationGracePeriodSeconds`は、引き継ぎを待てるよう、既定で300秒にしています。

Docker Composeの例は、mikanが1つの`all`の構成です。

### ロールを分けるときの数

| ロール | 数 |
| --- | --- |
| tenban | 1つ以上。増やすと、APIと配信の負荷を分けられる |
| neko | 1つ以上。複数動かしても、処理するのは1つだけで、残りは待機する |
| mikan | 1つ以上。録画を止めずに更新するには2つ以上 |
| nekonote | 1つ以上。増やすと、後処理を並行して進められる |
| kyusu | 0以上。ライブ視聴と録画の再生でサーバー側のトランスコードを使うときに動かす |
| nabe | 0から2。EDCBを使うときに、同じ局のライブ視聴と録画でチューナーを分け合うために動かす。2つ動かすと、1つが止まっても、もう1つが同じチューナーのTSを配信し続ける。Helmのチャートでは`roles.nabe.replicas`を2にする |

ロールを分けるときは、すべてのプロセスに同じDBの接続先と、同じアプリの秘密キーを渡してください。

## 監視

| エンドポイント | 用途 | 成功の条件 |
| --- | --- | --- |
| `/healthz` | liveness | プロセスが動いている |
| `/readyz` | readiness | DBに接続できる |
| `/metrics` | Prometheusのメトリクス | `metrics.listen`のアドレスで公開する |
| `/debug/pprof/` | Goのpprofのプロファイル | `metrics.pprof`を`true`にしたときだけ、`metrics.listen`のアドレスで公開する |

`/healthz`と`/readyz`は、認証なしで使えます。
`/readyz`は、チューナーサーバーの状態を判定に含めません。

ログは、JSON形式で標準出力に書きます。
各プロセスは、最後の8000行をメモリにも持ち、管理者は`/admin/logs`の画面で読めます。
OpenTelemetryのトレースを送るときは、`telemetry.otlp_endpoint`を設定してください。
メトリクスをOTLPで送るときは、`telemetry.otlp_metrics_endpoint`を設定してください（[telemetryの設定](configuration.md#telemetry)）。

### 通知する条件

録画の失敗のように、利用者に影響が出たことを通知するには、次の条件を監視先に設定してください。
閾値と待つ時間は目安です。運用に合わせて変えてください。

| 通知すること | PromQLの式 | 待つ時間 | 重大度 |
| --- | --- | --- | --- |
| 録画に失敗した | `time() - max by (reason) (kotatsu_recording_last_failure_timestamp_seconds{reason!="cancelled"}) < 600` | なし | critical |
| EPGの全量の同期が1時間を超えて終わっていない | `time() - max(kotatsu_epg_last_full_sync_timestamp_seconds) > 3600` | 5分 | warning |
| EPGの全量の同期が2時間を超えて終わっていない | `time() - max(kotatsu_epg_last_full_sync_timestamp_seconds) > 7200` | 5分 | critical |
| 予約の録画を録っているmikanが、60秒を超えてDBに書き込めていない | `kotatsu_mikan_database_unreachable_seconds{kind="recording"} > 60` | なし | warning |
| 予約の録画を録っているmikanが、240秒を超えてDBに書き込めていない | `kotatsu_mikan_database_unreachable_seconds{kind="recording"} > 240` | なし | critical |
| 保存先プールの空き容量が、閾値を下回ったままになっている | `max by (pool) (kotatsu_storage_pool_bytes{kind="available"}) < max by (pool) (kotatsu_storage_pool_threshold_bytes)` | 15分 | warning |
| 保存先プールの空き容量を、30分を超えて計測できていない | `max by (pool) (kotatsu_storage_pool_measurement_age_seconds) > 1800` | なし | warning |
| 競合している予約がある | `max(kotatsu_reservations{state="conflict"}) > 0` | なし | critical |
| 故障の状態のチューナーがある | `max by (index, name) (kotatsu_tuners{state="fault"}) > 0` | なし | critical |

- 録画の失敗の通知は最後の失敗から10分続きます。`cancelled`は、「中止」の状態を足す前のバージョンで、ユーザーが取り消した録画です。今は「中止」にするので、新しくは増えません。
- EPGの全量の同期は既定では30分ごとに行います。起動した直後は、まだ一度も同期していないので条件を満たします。待つ時間は、最初の同期が終わるまでの時間より長くしてください。
- 保存先プールの閾値は管理の「保存先」の画面で決めます。閾値が0のプールは通知しません。空き容量は5分ごとに計測するので、待つ時間はそれより長くしてください。

Prometheus Operatorのあるクラスターでは、Helm Chartの`metrics.prometheusRule.enabled`を`true`にすると、この条件のPrometheusRuleを作れます。
メトリクスは`metrics.podMonitor.enabled`で読み取ります。
Prometheusが`ruleSelector`でルールをラベルで選んでいるときは、`metrics.prometheusRule.labels`にそのラベルを足してください。

```yaml
metrics:
  podMonitor:
    enabled: true
    labels:
      release: kube-prometheus-stack
  prometheusRule:
    enabled: true
    labels:
      release: kube-prometheus-stack
```

閾値と待つ時間も`metrics.prometheusRule`の下の値で変えられます。

OTLPで送る監視先に、今の時刻を返す関数（PromQLの`time()`）がないときは、録画の失敗とEPGの同期の代わりに次の条件を使ってください。

- 録画の失敗は`kotatsu_recording_failures_total`の増加で判定します。`reason`が`cancelled`のものは除きます。ただし、録画中にすべてのプロセスが落ちたときの失敗は、検出できないことがあります。
- EPGの同期は`kotatsu_epg_full_sync_age_seconds`が3600（warning）か7200（critical）を超えたかで判定します。起動してから一度も同期していない間は、この値が出ません。

## 不具合の報告

1. 管理者で`/admin/logs`を開きます。直近のログと、チューナーサーバーのログが並びます。「警告とエラーだけ」と検索で、起きたときの行を確認できます。
2. 「Issue にする」を押すと、秘密の値、IPアドレス、ホスト名、メールアドレス、ホームフォルダのユーザー名などをマスクした報告が、確認のダイアログに出ます。どの欄も書き換えたり消したりできます。
3. 「GitHub で開く」を押すと、このブラウザでGitHubの不具合の報告のフォームが開き、バージョン、環境、ログが入ります。起きたことと再現の手順を書いて、送ってください。KotatsuのサーバーからGitHubには何も送りません。

URLの長さには上限があるので、フォームに入るのは、警告とエラーを先に、新しい順に選んだ行だけです。全部のログが要るときは、確認のダイアログの「コピー」か「ダウンロード」で全部入りの報告を取り、Issueに貼るか添付してください。マスクする規則は形で当てるので、貼る前にもう一度内容を確認してください。

ログはプロセスごとに持つので、ロールを分けた構成では、画面に出るのは、答えたtenbanのログだけです。ほかのロールのログは、次のように集めて、報告に足してください。マスクしていないので、貼る前に秘密の値やホスト名を消してください。

```sh
kubectl logs -l app.kubernetes.io/component=neko --tail=1000
kubectl logs -l app.kubernetes.io/component=mikan --tail=1000
kubectl logs -l app.kubernetes.io/component=nekonote --tail=1000
kubectl logs -l app.kubernetes.io/component=kyusu --tail=1000
# チューナーサーバーにEDCBを使い、nabeを動かしているとき
kubectl logs -l app.kubernetes.io/component=nabe --tail=1000
```

## アカウントの復旧

ユーザーがパスワードを忘れたときは、`kotatsu user set-password`で設定し直せます。
新しいパスワードは、標準入力から読みます。

```bash
kotatsu user set-password <ユーザー名>
```

認証アプリの端末とリカバリーコードをなくしたときや、アプリの秘密キーを変えたときは、TOTPの確認を通れません。
`kotatsu user reset-totp`でTOTPとリカバリーコードを消すと、次にパスワードでログインするときに、TOTPを登録し直せます。
パスキーを登録しているユーザーは、パスキーでログインしてから登録し直します。

```bash
kotatsu user reset-totp <ユーザー名>
```

`kotatsu admin setup-token`でセットアップトークンを発行できるのは、管理者がまだいないときだけです。
