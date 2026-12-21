# Kotatsuへの貢献

Kotatsuに関心を持っていただき、ありがとうございます。
不具合の報告、機能の提案、プルリクエストを歓迎します。

## 不具合の報告と機能の提案

- [Issue](https://github.com/SlashNephy/kotatsu/issues/new/choose)から、テンプレートに沿って書いてください。
- 使い方の質問は、[Discussions](https://github.com/SlashNephy/kotatsu/discussions)へお願いします。
- 脆弱性は、Issueではなく、[セキュリティポリシー](SECURITY.md)に沿って非公開で伝えてください。

## 受理しない提案・変更

Kotatsuでスコープ外としている機能に関する提案および変更は、受け付けません（[設計書 0.5](../docs/spec.v1.md#05-スコープ外)）。

## 開発の準備

手元で動かす手順は、[開発](../docs/development.md)にまとめています。
テストの書き方と、CIで実行する検査は[テスト](../docs/testing.md)にまとめています。
ツールは[mise](https://mise.jdx.dev/)で入れます。

```bash
mise install
mise -C backend install
mise run dev
```

## 変更を送る前に

次の確認がすべて通ることを確認してから、プルリクエストを送ってください。

| コマンド | 内容 |
| --- | --- |
| `mise run //backend:generate` | 生成物 (sqlc、gqlgen、go-enum、wire、mockgen、GraphQLのスキーマなど) を作り直す。生成物の差分も一緒にコミットする |
| `mise run //backend:lint` | golangci-lintを実行する |
| `mise run //backend:test:db` | Goのテストを実行する。DBを使うテストのために、開発用のComposeの`postgres-test`（`127.0.0.1:55433`）を起動して使う |
| `mise run //frontend:check` | 画面のlintと型を確認する |
| `mise run //frontend:test` | 画面のテストを実行する |

プルリクエストでは、脆弱性と設定の誤りも検査します。次の道具が見つけると、そのジョブと、必須のチェックの`ci`が失敗し、マージできなくなります。CodeQLの結果は、Code scanningにも載ります。

| 道具 | 失敗する条件 |
| --- | --- |
| govulncheck | Goのコードが、脆弱性のある関数を呼び出している |
| Trivy | プルリクエストで作ったイメージに、修正バージョンのある、重さがHIGH以上の脆弱性がある |
| pnpm audit | 画面の依存に、重さがhigh以上の勧告がある |
| kube-linter | `deploy/kubernetes/`のマニフェストに指摘がある |
| CodeQL | コードにアラートがある |

規則を外したり、コメントで抑えたりして通さず、コードや依存を修正してください。誤検知と思うときは、プルリクエストでそう書いてください。CodeQLの誤検知は、メンテナーがCode scanningでdismissすれば数えなくなります。

## 設計書

振る舞い、仕様、既定値を変える変更では、同じプルリクエストで[設計書](../docs/spec.v1.md)の該当するセクションも修正してください。
テーブル (既定値の一覧など) や、同じことを書いた別のセクションも忘れずに修正します。

## 破壊的変更

更新した利用者に対処が要る変更では、同じプルリクエストで[破壊的変更](../docs/breaking-changes.md)に、変わったことと対処を書いてください。
既定値を変えて今の動きが変わるとき、データを消し始めるとき、リバースプロキシなどの構成を変える必要があるときなどが当たります。
書く先は、先頭のバージョンの見出しの下です。先頭の見出しが既にリリースしたバージョンなら、その次のバージョンの見出しを足します。

## コミットとプルリクエスト

- コミットメッセージは[Conventional Commits](https://www.conventionalcommits.org/ja/v1.0.0/)の形式で書きます (例: `feat: 番組表で日付を選べるようにする`)。
- プルリクエストのタイトルも Conventional Commits の形式で書きます。タイトルの種類 (`feat`、`fix`、`perf`、`docs`) から、リリースノートで分けるためのラベルが付きます。フォークからのプルリクエストには、メンテナーが手で付けます。
- コード内のコメント、コミット、プルリクエストは日本語で、ログとエラーメッセージは英語で書きます。
- プルリクエストは、できるだけ小さく保ってください。
- PR に動作確認のスクリーンショットや動画を添付する際は、著作物が映り込まないように配慮してください。

## 行動規範

このプロジェクトに参加する人は、[行動規範](CODE_OF_CONDUCT.md)を守ってください。
