# 開発

このドキュメントは、手元でKotatsuを動かして開発する手順をまとめたものです。
運用のための手順は[セットアップ](setup.md)にあります。

## 必要なもの

- [mise](https://mise.jdx.dev/)：Go、Node.js、pnpmなどのツールを、決めたバージョンで入れます。
- Docker（Compose v2を含む）：PostgreSQL、モックのチューナーサーバー、Kotatsuを動かします。

ツールは、リポジトリの直下で次のコマンドを実行して入れてください。
`mise install`は、そのディレクトリの`mise.toml`のツールだけを入れるので、`backend/`のツール（golangci-lint、sqlc、atlas）は`backend/`で入れます。

```bash
mise install
mise -C backend install
```

開発用の環境は、画面をhttpsで配信します（#2121）。
証明書は[mkcert](https://github.com/FiloSottile/mkcert)で作るので、ブラウザがその証明書を信頼するよう、初めに一度だけ、mkcertのCAを手元に入れてください。
このコマンドは、OSとブラウザの信頼する証明書にCAを足すので、パスワードを求められることがあります。

```bash
mise exec -- mkcert -install
```

## Docker Composeで動かす

リポジトリの直下の[compose.yaml](../compose.yaml)は、開発のための構成です。
手元のソースをコンテナにマウントし、Kotatsuと画面の開発サーバーを動かします。
PostgreSQL、モックのチューナーサーバー、Dexも一緒に動かします。

```bash
mise run dev
```

`mise run dev`は、`docker compose up --build`に、手元のユーザーのUIDとGIDを渡して実行します。
コンテナの中で作ったファイルを、手元のユーザーの持ち物にするためです。
その前に、`mise run dev:cert`で、`localhost`の証明書を`docker/dev-certs/`に作ります（作ってあれば作り直しません）。

| サービス | 内容 | 手元からの接続先 |
| --- | --- | --- |
| `postgres` | PostgreSQL 19 | `127.0.0.1:55432`（ユーザーとパスワードはどちらも`postgres`） |
| `postgres-test` | DBを使うGoのテスト専用のPostgreSQL 19。`mise run dev`では起動しません（後述の「テストを流す」） | `127.0.0.1:55433`（ユーザーとパスワードはどちらも`postgres`） |
| `faketuner` | モックのチューナーサーバー（`backend/internal/cmd/faketuner`） | `127.0.0.1:40772` |
| `dex` | 開発用のOIDCのIdP（[Dex](https://dexidp.io/)） | `http://dex.localhost:5556/dex` |
| `kotatsu` | 全ロールを1つのコンテナで動かします | なし（`web`がプロキシします） |
| `web-install` | 画面の依存を入れます | なし |
| `web` | 画面の開発サーバー（Vite）。ブラウザはここを開きます。httpsで配信し、APIへは`X-Forwarded-Proto`を付けてプロキシします | `https://localhost:8080` |
| `generate` | SQLとGraphQLのスキーマの変更から、生成物を作り直します | なし |
| `relay` | 画面のクエリの変更から、Relayの生成物を作り直します | なし |

モックのチューナーサーバーは、`backend/testdata/ts/test.ts`を、すべてのサービスのストリームとして流します。
番組表も、テスト用のものを返します。
実際のチューナーサーバーにつなぐ方法は、後述の「実際のチューナーサーバーにつなぐ」を見てください。

秘密キーと、Dexのユーザーのパスワードは、開発専用の固定の値です。
この構成を運用に使わないでください。運用の例は[deploy/compose/compose.yaml](../deploy/compose/compose.yaml)にあります。

DBと録画は、Composeのボリュームに残ります。
消して初めからやり直すときは、`docker compose down --volumes`を実行してください。

タイムシフトのバッファの置き場所（`/timeshift`）も設定してあります。
管理の画面のタイムシフトで録るサービスを選ぶと、録り始めます。選ぶまでは何も録りません。

### ポートを変える

ほかのアプリが8080番を使っていれば、`KOTATSU_DEV_PORT`で変えられます。

```bash
KOTATSU_DEV_PORT=18080 mise run dev
```

### 実際のチューナーサーバーにつなぐ

`KOTATSU_DEV_TUNER_URL`にチューナーサーバーのURLを渡すと、モックのチューナーサーバーの代わりにつなぎます。
あわせて`KOTATSU_DEV_DB`に名前を渡し、DBと録画を別のボリュームに分けてください。

```bash
KOTATSU_DEV_TUNER_URL=http://192.0.2.10:40772/ KOTATSU_DEV_DB=real mise run dev
```

`KOTATSU_DEV_DB=real`なら、DBは`kotatsu-dev_postgres-real`、録画は`kotatsu-dev_recordings-real`のボリュームに置きます。生成ファイルとタイムシフトのバッファも、同じく名前を分けます。
渡さなければ、`kotatsu-dev_postgres`と`kotatsu-dev_recordings`を使います。
モックのチューナーサーバーの番組表と、実際の番組表が混ざらないようにするためです。
モックのチューナーサーバーのサービスには、実際のサービスと同じIDのものもあります。

同じ名前を渡せば、前のデータの続きから使えます。
ボリュームを分けても、ポートは同じなので、2つを同時には動かせません。
切り替えるときは、`docker compose down`で止めてから起動し直してください。

実際のチューナーサーバーを、ほかのKotatsuやEPGStationと一緒に使っているときは、チューナーを取り合うことに気をつけてください。
開発環境でライブを見たり、ルールで録画したりすると、そのぶんのチューナーを使います。

### ログインする

`https://localhost:8080/login`を開き、「Dexでログイン」を押してください。
Dexの画面で、次のどれかのユーザーでログインします。
パスワードはどれも`password`です。

| メールアドレス | Kotatsuのロール |
| --- | --- |
| `admin@example.com` | 管理者 |
| `member@example.com` | メンバー |
| `viewer@example.com` | 視聴者 |

初めてログインすると、Kotatsuにユーザーが作られます。
ロールは、Dexのユーザーのグループで決まります。
OIDCでのログインには、認証アプリの登録が要りません。

ユーザーとパスワードは、[docker/dex/kotatsu.yaml](../docker/dex/kotatsu.yaml)で変えられます。
DexのissuerのURLは`dex.localhost`です。
ブラウザは`*.localhost`を手元のマシンに向けるので、そのまま開けます。

初回セットアップの画面（`/setup`）で、パスワードでログインする管理者を作ることもできます。
その場合は、`kotatsu`のログに出るセットアップ用のトークンを使ってください。

```bash
docker compose logs kotatsu | grep setup_token
```

パスワードでログインすると、認証アプリ（TOTP）の登録を求められます。
パスワードでのログインには、第二要素が必須だからです。

## ソースの変更を反映する

`mise run dev`で動かしている間は、ソースを保存すると、次のように反映されます。

| 変えたもの | 反映のしかた |
| --- | --- |
| Goのソース（`backend/`の`cmd/`、`internal/`） | `kotatsu`がビルドし直し、マイグレーションを当ててから起動し直します。数秒かかり、その間はAPIが502を返します |
| 画面のソース（`frontend/src/`） | 開発サーバーが、ページを読み込み直さずに差し替えます |
| SQLのクエリやスキーマ（`backend/db/queries/`、`backend/db/schema.sql`）、GraphQLのスキーマ（`backend/internal/web/graph/schema/`） | `generate`が、sqlcとgqlgenの生成物と`frontend/schema.graphql`を作り直します。続けて、Goのビルドと`relay`が動きます |
| 画面のGraphQLのクエリ | `relay`が、`__generated__`と、クエリのIDと本文の対応表（`backend/internal/web/graph/persisted/queries.json`）を作り直します。Kotatsuは、知らないIDが届くとこの対応表を読み直すので、起動し直しません |

`relay`は、書き換える前のクエリも対応表に残します。
クエリを変えたら、コミットする前に`mise run //frontend:relay`を実行してください。対応表を空にしてから作り直すので、使わなくなったクエリが消えます。

マイグレーションは自動では作りません。
`backend/db/schema.sql`を変えたら、`mise run //backend:db:diff -- <名前>`でマイグレーションを作ってください。

ビルドに失敗したときは、`docker compose logs -f kotatsu`でエラーを確認してください。
修正して保存すると、またビルドします。

`frontend/pnpm-lock.yaml`を変えたときは、依存を入れ直してから、開発サーバーを起動し直してください。

```bash
docker compose up web-install
docker compose restart web
```

`Dockerfile`や、ルートと`backend/`と`frontend/`の`mise.toml`、`mise.dev.toml`を変えたときは、`mise run dev`を実行し直してください。
開発用のイメージを作り直します。

`mise run //frontend:dev`は、Composeの外で画面の開発サーバーを`https://localhost:5173`に起動します。
Composeを使わずに、手元でKotatsuを`127.0.0.1:8080`に起動しているときに使います。
画面の開発サーバーは、Kotatsuへプロキシするときに`X-Forwarded-Proto`などを付けるので、手元のKotatsuには、`KOTATSU_SERVER_TRUSTED_PROXIES=127.0.0.1/32,::1/128`を渡して、画面の開発サーバーを信頼させてください。

### 画面の要素からソースを辿る

画面の開発サーバーでは、[React Grab](https://github.com/aidenybai/react-grab)が動きます。
画面の下のツールバーから選ぶモードに入り、要素をクリックすると、その要素のHTMLと、それを描いたコンポーネントとファイルの名前をクリップボードにコピーします。
コーディングエージェントに画面の場所を伝えるときに使います。

本番のビルドと静的なデモには含めません。
バージョンの問い合わせ（`react-grab.com`）は切っています。
ただし、React Grabの表示に使うフォントを、ブラウザが`fonts.googleapis.com`から読み込みます。

## テストを流す

DBを使うGoのテストは、`KOTATSU_TEST_DATABASE_URL`にPostgreSQLの接続先を渡したときだけ実行されます。
渡さなければ、DBを使うテストを飛ばします。

DBを使うテストも流すときは、次のコマンドを実行します。

```bash
mise run //backend:test:db
```

`mise run //backend:test:db`は、Composeの`postgres-test`サービスだけを起動し、そこに向けてテストを流します。
`mise run //backend:test:db ./internal/usecase/reserve`のようにパッケージを渡すと、そのパッケージだけを流します。
開発用のスタックは起動しなくても構いません。

`postgres-test`は、テスト専用のPostgreSQLです。
開発用のスタックの`postgres`とは別に動くので、テストを並べて流しても、スタックの接続が拒否されません。
`postgres-test`は、Composeのprofileの`test`に入れてあるので、`mise run dev`では起動しません。

テストは、テストごとに一時的なDB（`kotatsu_test_*`）を作り、終わると消します。
マイグレーションを適用したテンプレートのDB（`kotatsu_template_*`）は消さずに残し、次のテストでも複製して使います。マイグレーションの内容が変われば、別のテンプレートを作ります。
`postgres-test`は、データをメモリ（tmpfs）に置き、ディスクへの書き込みを待ちません。
テストが途中で止まって`kotatsu_test_*`が残ったときや、古いテンプレートが増えたときは、次のコマンドで再起動すると消えます。

```bash
docker compose restart postgres-test
```

`postgres-test`を止めるときは、`docker compose stop postgres-test`を実行します。
`docker compose down`は、開発用のスタックも止めます。

`postgres-test`だけを起動し、テストのコマンドを自分で組み立てることもできます。

```bash
docker compose up -d --wait postgres-test
KOTATSU_TEST_DATABASE_URL='postgres://postgres:postgres@127.0.0.1:55433/postgres?sslmode=disable' go -C backend test -race -p 4 ./internal/usecase/reserve/...
```

## READMEのスクリーンショットを撮る

READMEのスクリーンショット（`docs/screenshots`）は、静的なデモから撮ります。

```bash
mise run //frontend:screenshots
```

mainへのpushのたびにCIが撮り直し、差があれば、画像を差し替えるPRを自動で作ってマージします。
手で撮った画像をコミットする必要はありません。
GitHubのSocial previewに使う`docs/screenshots/social-preview.png`も、番組表とライブ視聴の画像からここで合成します。GitHubへの反映は自動ではないので、この画像が大きく変わったら、リポジトリのSettingsのSocial previewからアップロードし直します。
手元ではフォントなどがCIと違うので、撮るとすべての画像が書き換わります。撮れるかどうかや、見た目を確認するのに使い、書き換わった画像はコミットしないでください。

## よく使うコマンド

タスクは、プロジェクトごとに`backend/`と`frontend/`の`mise.toml`にあり、`//backend:`や`//frontend:`を付けて呼びます。

| コマンド | 内容 |
| --- | --- |
| `mise run dev` | 開発用のComposeを動かす。ソースを保存すると、その場で反映される |
| `mise run check` | 変えたファイルに関わる検査（決まり、生成物、lint、型、テスト、ビルド）をまとめて流す。Dockerが要る（[testing.md](testing.md#手元でまとめて流す検査)） |
| `mise run //backend:generate` | sqlc、gqlgen、GraphQLのスキーマなどの生成物を作り直し、マイグレーションを検証する |
| `mise run //backend:test` | Goのテストを`-race`付きで実行する |
| `mise run //backend:test:db` | `postgres-test`を起動し、DBを使うテストも含めてGoのテストを実行する |
| `mise run //backend:lint` | golangci-lintを実行する |
| `mise run test:tuner-servers` | 実物のMirakurun、mirakc、MahironをDockerで起動し、クライアントのテストを向ける |
| `scripts/check-previous-queries.sh` | 直前のリリースの画面のクエリを、今のGraphQLのスキーマで実行できるか確認する |
| `mise run //frontend:lint` | 画面のlintと型を確認する |
| `mise run //frontend:test` | 画面のテストを実行する |
| `mise run //frontend:storybook:layout` | Storybookをビルドし、長い文字列でも部品がはみ出さず重ならないことと、Storyの`play`の関数を最後まで実行できることを検査する |
| `mise run //frontend:screenshots` | READMEのスクリーンショットをデモから撮り直し、`docs/screenshots`に出力する |
| `mise run //backend:db:diff -- <名前>` | `backend/db/schema.sql`の変更からマイグレーションを作る |
