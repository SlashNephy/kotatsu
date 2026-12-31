# EmptyState

一覧が空のときに出す表示で、見出しと手がかりの 2 行に、何の一覧かが分かるアイコンを添えます（hand-written from `frontend/src/futon/EmptyState.tsx`。プレビューは静的な再現です）。

- Mantine の `Alert color="gray"` で描きます（`neutral-light` の地、`radius-lg`）。
- 見出しは何もないことをやわらかく伝えます（「まだ通知はありません」「これからの予約はありません」）。
- 手がかりは、次にどうすればよいかを 1 文で書きます（「番組表の番組から録画予約するか、ルールを作ると、ここに並びます。」）。手がかりの文字は `dimmed`、14px です。
- 手がかりを書かないときは、理由を `noHint` で選びます。できることがない（`no-action`）、すぐ近くに追加の入力欄がある（`add-form`）、見出しに書いてある（`in-title`）の 3 つです。
- アイコンは lucide の線のアイコンを 20px で使い、読み上げからは隠します。
- 読み上げの役割は `status` にします。`Alert` の既定の `alert` は、失敗のように急いで伝えるものに使います。

利用者が渡すもの：`icon`（lucide のアイコン）、`title`、`hint` か `noHint` のどちらか。
