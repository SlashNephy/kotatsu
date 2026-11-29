import type { ComboboxProps } from '@mantine/core';

// settingsComboboxProps は、操作バーの設定のメニューに置く選択欄の、一覧の出し方。
// 別のウィンドウに移っても開けるよう、一覧をプレイヤーの中に描く。
// 設定のメニューは高さの小さい画面で中をスクロールさせるので (#2291)、一覧がその枠で切れないよう、画面を基準に置く。
export const settingsComboboxProps = {
  withinPortal: false,
  floatingStrategy: 'fixed',
} satisfies ComboboxProps;
