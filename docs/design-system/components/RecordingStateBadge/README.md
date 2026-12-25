# RecordingStateBadge

録画の状態を色の付いたバッジで示します（hand-written from `frontend/src/recordings/RecordingStateBadge.tsx`。プレビューは静的な再現です）。

| 状態 | 色 | トークン |
| --- | --- | --- |
| 録画中 | みかん色、赤い点の明滅 | `primary-light`、`primary-light-color`、`recording-dot` |
| 完了、中止 | 灰色 | `neutral-light`、`neutral-light-color` |
| ドロップあり、途切れあり | 琥珀色 | `warning-light`、`warning-light-color` |
| 失敗、知らない状態 | 赤 | `danger-light`、`danger-light-color` |

- バッジの地の赤は、録画の失敗のように問題が起きたときだけ使います。警告は琥珀色にします。
- 知らない状態は完了として扱わず、失敗の表示にします。
- 録画中の点は 2 秒で息をするように明滅します。動きを減らす設定では明滅させずに点だけを出します。
- 色だけで見分けさせず、必ず状態の文言を添えます。

利用者が渡すもの：`state`（`RECORDING`、`COMPLETED`、`COMPLETED_WITH_ERRORS`、`PARTIAL`、`FAILED`、`STOPPED`）、必要なら `size`。
