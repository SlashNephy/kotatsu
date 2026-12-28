// プレイヤーの操作バーを、いつ隠すか。nebula のプレイヤーと揃える。

// controlsHideDelayMs は、操作がなくなってから、操作バーを隠すまでのミリ秒。
export const controlsHideDelayMs = 2500;

// shouldHoldControls は、操作がなくなって隠す時間になっても、操作バーを出したままにするかどうか。
// マウスが操作バーの上にある間、操作バーの中を押したまま動かしている間 (シークバーを掴んでいる間)、
// 設定や選択肢を開いている間は、使っている最中なので隠さない。キーボードで操作バーにフォーカスを移している間も、
// 操作している先が見えなくならないよう隠さない。
export function shouldHoldControls({
  pointerOverControls,
  pressingControls,
  menuOpened,
  keyboardFocused,
}: {
  pointerOverControls: boolean;
  pressingControls: boolean;
  menuOpened: boolean;
  keyboardFocused: boolean;
}): boolean {
  return pointerOverControls || pressingControls || menuOpened || keyboardFocused;
}
