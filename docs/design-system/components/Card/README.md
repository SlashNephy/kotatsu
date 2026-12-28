# Card

内容をまとめる面で、Mantine の `Card withBorder` を使います（hand-written from `@mantine/core` Card。プレビューは静的な再現です）。

- 地は `surface`（ライトは白、ダークは `kogecha-6`）で、`body` の上に置きます。
- 枠は `border`、角丸は `radius-lg`、内側の余白は `space-md` です。
- 浮きは影より枠で見せます。影（`shadow-md`）を使うのは、浮かせて見せたいカードだけです。
- 保存の結果を出す欄をカードの上に置きません。保存の結果は画面の下のトーストで通知します。

利用者が渡すもの：カードの内容（見出しは `h4`、補足は `dimmed`）。
