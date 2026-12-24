import i18next from 'i18next';
import {
  Anchor,
  Autocomplete,
  createTheme,
  defaultVariantColorsResolver,
  Modal,
  MultiSelect,
  NumberInput,
  Popover,
  Select,
  Table,
  TagsInput,
  Textarea,
  TextInput,
  rem,
  type MantineColorsTuple,
  type VariantColorsResolver,
} from '@mantine/core';

import { passwordManagerIgnoreProps } from './passwordManager';

// futon は、Mantine に重ねる Kotatsu 用のテーマと部品 (設計書 10.1、10.2)。

// みかん色。ライトテーマのアクセントにする。
export const mikan: MantineColorsTuple = [
  '#fff3e6',
  '#ffe4cc',
  '#ffc799',
  '#ffa862',
  '#ff8e35',
  '#ff7d18',
  '#ff7407',
  '#e36200',
  '#ca5600',
  '#b04800',
];

// 琥珀色。警告に使う。赤は、録画の失敗のように問題が起きたときだけ使う。
const amber: MantineColorsTuple = [
  '#fff8e1',
  '#ffefcc',
  '#ffdd9b',
  '#ffca64',
  '#ffba38',
  '#ffb01b',
  '#ffab09',
  '#e39500',
  '#ca8400',
  '#af7100',
];

// 焦げ茶。ダークテーマ (夜のこたつ) の背景と面に使う。dark[7] が背景、dark[6] が面になる。
export const kogecha: MantineColorsTuple = [
  '#e9e1da',
  '#c9bcb0',
  '#a3948a',
  '#7d6e64',
  '#5c4f47',
  '#43382f',
  '#352c25',
  '#2a221c',
  '#211a15',
  '#18130f',
];

// 灰色。Mantine の既定の gray は青みがあり、生成りと焦げ茶から浮くので、焦げ茶に寄せた暖かい灰色にする。
// gray[6] は白と生成りの上で 3:1 を満たし、入力欄やチェックボックスの枠に使う。
const hai: MantineColorsTuple = [
  '#faf8f4',
  '#f3efe8',
  '#e9e3d9',
  '#ddd5c8',
  '#cbc1b3',
  '#ada294',
  '#8a7f74',
  '#5a5049',
  '#3d3631',
  '#26211d',
];

// 濃い琥珀色。amber の 10 色には生成りや薄い琥珀色の上で文字に使える濃さがないので、ライトテーマの警告の文字に足す。
const kohaku = '#8a5a00';

// default の部品 (ボタンなど) の枠は、背景との境が見えるよう 3:1 を満たす色にする (設計書 10.2)。
const variantColorResolver: VariantColorsResolver = (input) => {
  const colors = defaultVariantColorsResolver(input);
  if (input.variant === 'default') {
    return { ...colors, border: `${rem(1)} solid var(--kotatsu-control-border)` };
  }
  return colors;
};

export const theme = createTheme({
  primaryColor: 'mikan',
  primaryShade: { light: 6, dark: 5 },
  colors: { mikan, amber, gray: hai, dark: kogecha },
  // filled の部品の文字は地の明るさで黒か白にする。みかん色と琥珀色の地には黒い文字を載せる (設計書 10.2)。
  autoContrast: true,
  variantColorResolver,
  // 角丸は大きめにする。
  defaultRadius: 'lg',
  // OS で動きを減らす設定にしていれば、Mantine の部品の動きを止める (設計書 10.2)。
  respectReducedMotion: true,
  // 押せる部品 (リンク、ボタン、チェックボックスなど) の上では、ポインターのカーソルにする。
  // Mantine の既定は default なので、Anchor のリンクの上でも矢印のままになる。
  cursorType: 'pointer',
  // 本文と見出しは、同梱した丸ゴシック体にする。本文の M PLUS Rounded 1c は、数字の幅が揃うので、日時の桁も揃う。
  // Kotatsu Fallback は、本文のフォントが届くまで代わりに描くフォント (fallbackFont.css)。
  fontFamily:
    '"M PLUS Rounded 1c", "Kotatsu Fallback", system-ui, -apple-system, "Hiragino Sans", "Noto Sans JP", sans-serif',
  headings: { fontWeight: '700' },
  // ボタンなどの文字の太さ。同梱するフォントは 400、500、700 だけで、Mantine の既定の 600 はブラウザが 700 で描くので、描く太さと同じ 700 にする。
  fontWeights: { medium: '700' },
  other: {
    // 生成り色。ライトテーマの背景に使う。
    kinari: '#fbf7ef',
  },
  // 文字を打つ欄は、既定でパスワードマネージャーに埋めさせない (#1709)。
  // パスワードの欄 (PasswordInput) と、ワンタイムパスワードの欄 (PinInput) は除く。
  // ログインのユーザー名は、CredentialTextInput で描いて、この既定を外す。
  components: {
    // 縦に並べたとき、文字の右の空きまで押せるようにならないよう、文字の幅にとどめる。
    Anchor: Anchor.extend({ styles: { root: { width: 'fit-content', maxWidth: '100%' } } }),
    // ポップオーバー (メニュー、選択肢の一覧を含む) は、押した部品が画面の外に出たと判定しても隠さない (#1663)。
    // 開き直すと、閉じたときの位置で一度描き、画面の右へはみ出す。スマートフォンのブラウザはレイアウトの幅を広げるので、
    // ヘッダーの部品が画面の外に出たと判定して隠す。隠すと幅 0 で位置を計り直して、またはみ出す。これを繰り返し、2 回目からは開かない。
    Popover: Popover.extend({ defaultProps: { hideDetached: false } }),
    // ダイアログの × のボタンに名前を付ける (#2562)。Mantine の既定では名前がなく、支援技術では何のボタンか分からない。
    // 言語は起動したときに決まるが、テーマはそれより前に作ることがあるので、描くときに文言を読む。
    // ダイアログは画面の上下の中央に出す。
    Modal: Modal.extend({
      defaultProps: {
        centered: true,
        closeButtonProps: {
          get 'aria-label'() {
            return i18next.t('app.close');
          },
        },
      },
    }),
    Autocomplete: Autocomplete.extend({ defaultProps: { ...passwordManagerIgnoreProps } }),
    MultiSelect: MultiSelect.extend({ defaultProps: { ...passwordManagerIgnoreProps } }),
    NumberInput: NumberInput.extend({ defaultProps: { ...passwordManagerIgnoreProps } }),
    Select: Select.extend({ defaultProps: { ...passwordManagerIgnoreProps } }),
    TagsInput: TagsInput.extend({ defaultProps: { ...passwordManagerIgnoreProps } }),
    Textarea: Textarea.extend({ defaultProps: { ...passwordManagerIgnoreProps } }),
    TextInput: TextInput.extend({ defaultProps: { ...passwordManagerIgnoreProps } }),
    // 縞模様の行の色。Mantine の既定は、ダークテーマで dark[6] になり、カードの面と同じ色で縞が見えない。
    Table: Table.extend({ defaultProps: { stripedColor: 'var(--kotatsu-table-striped)' } }),
  },
});

export const cssVariablesResolver = () => ({
  variables: {},
  light: {
    '--mantine-color-body': '#fbf7ef',
    // 押せない部品の色。Mantine の既定は青みのある灰色で、生成りの背景から浮くので、生成りに寄せた暖かい灰色にする。
    '--mantine-color-disabled': '#efe8dd',
    '--mantine-color-disabled-color': '#a89c8f',
    '--mantine-color-disabled-border': '#ddd3c5',
    // 文字の色は生成りとカードの白の上で 4.5:1 を満たす濃さにする (設計書 10.2)。
    '--mantine-color-dimmed': kogecha[3],
    '--mantine-color-anchor': mikan[9],
    '--mantine-color-error': 'var(--mantine-color-red-9)',
    '--mantine-color-success': 'var(--mantine-color-teal-9)',
    '--mantine-color-red-text': 'var(--mantine-color-red-9)',
    '--mantine-color-teal-text': 'var(--mantine-color-teal-9)',
    '--mantine-color-teal-light-color': '#067052',
    '--mantine-color-amber-text': kohaku,
    '--mantine-color-amber-light-color': kohaku,
    // 赤い filled の部品は、白い文字が 4.5:1 を満たすよう、地を濃くする。
    '--mantine-color-red-filled': 'var(--mantine-color-red-9)',
    '--mantine-color-red-filled-hover': 'var(--mantine-color-red-8)',
    // gray の filled の地 (無効のバッジなど) は白い文字が 4.5:1 を満たすよう、outline の文字と灰色の文字は生成りの上で 4.5:1 を満たすよう、gray[7] にする。
    '--mantine-color-gray-filled': hai[7],
    '--mantine-color-gray-filled-hover': hai[8],
    '--mantine-color-gray-outline': hai[7],
    '--kotatsu-control-border': hai[6],
    // フォーカスの輪。みかん色は生成りの上で 3:1 に届かないので、濃いみかん色にする。
    '--kotatsu-focus-ring': mikan[9],
    '--kotatsu-table-striped': 'var(--mantine-color-gray-0)',
    // テーブルの見出しの行は、縞模様の行と色の濃さを変えて見分ける。
    '--kotatsu-table-header': hai[2],
  },
  dark: {
    '--mantine-color-body': kogecha[7],
    // Mantine の既定では、押せないボタンの背景が dark[6] で、カードの面と同じ色になり、ボタンに見えない。一段明るくする。
    '--mantine-color-disabled': kogecha[5],
    '--mantine-color-error': 'var(--mantine-color-red-5)',
    '--mantine-color-success': 'var(--mantine-color-teal-4)',
    '--mantine-color-red-filled': 'var(--mantine-color-red-9)',
    '--mantine-color-red-filled-hover': 'var(--mantine-color-red-8)',
    // gray の filled の地は、白い文字が 4.5:1 を満たすよう gray[7] にする。Mantine の既定の gray[5] では 2.4:1 になる。
    '--mantine-color-gray-filled': hai[7],
    '--mantine-color-gray-filled-hover': hai[8],
    // gray の薄い塗り (空の状態の Alert など)。Mantine の既定は gray[9] を暗くした黒に近い色で、焦げ茶の背景に沈むので、カードの面と同じ色にする。
    '--mantine-color-gray-light': kogecha[6],
    '--mantine-color-gray-light-hover': kogecha[5],
    '--kotatsu-control-border': '#8a7b70',
    // 縞模様の行は、カードの面 (dark[6]) より一段明るくする。
    '--kotatsu-table-striped': kogecha[5],
    // ダークテーマの見出しの行は、カードの面より一段暗くする。
    '--kotatsu-table-header': kogecha[7],
  },
});
