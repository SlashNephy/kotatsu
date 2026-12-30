# Button

操作を 1 つ実行するボタンで、Mantine の `Button` をそのまま使います（hand-written from `@mantine/core` Button。プレビューは静的な再現です）。

- 既定は `filled` で、`primary` の地に `on-primary` の文字を載せます。1 つの画面で最も大事な操作に使います。
- 並べる操作は `variant="default"`（`control` の地、`control-border` の枠）、目立たせない操作は `variant="subtle"` にします。
- `color="red"`（`danger`）は、取り消せない操作（ユーザーの削除、パスワードの設定し直しなど）と、今の状態を終わらせる操作（ログアウト、プレイヤーを閉じる操作など）だけに使います。
- 設定の値はふつう変えたらすぐ保存し、保存のボタンを置きません。並び順のように続けて変えるものを含むセクションだけ、まとめて保存するボタンを置きます（設計書 10.2）。
- 角丸は `radius-lg`（16px）、高さ 36px、左右の余白 18px、文字は 14px です。
- 文字の太さは 700 です（`fontWeights.medium`）。同梱するフォントに 600 がないので、描く太さと同じにしています。
- `primary` の地の文字は黒（`on-primary`）で、ライト 7.8:1、ダーク 8.2:1 です。`color="red"` は `danger`（red-9）の地に白い文字で 5.5:1 です。
- フォーカスの輪は `focus-ring` です。

利用者が渡すもの：ボタンの文言（動詞で終える。「録画予約」「キャンセル」）、`onClick`、必要なら `leftSection` の lucide のアイコン（16px）。
