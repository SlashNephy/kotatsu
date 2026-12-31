import i18next from 'i18next';
import {
  Alert,
  Anchor,
  Autocomplete,
  Breadcrumbs,
  createTheme,
  defaultVariantColorsResolver,
  Drawer,
  LoadingOverlay,
  Modal,
  MultiSelect,
  NumberInput,
  PinInput,
  Popover,
  Select,
  Table,
  TagsInput,
  Textarea,
  TextInput,
  rem,
  Slider,
  V9_DEFAULT_COLORS,
  v9CssVariablesResolver,
  type CSSVariablesResolver,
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
  // 赤や青などの既定の色は、Mantine 9 の値のまま使う。10 で変わった値では、エラーの文字がダークテーマで AA に届かない (#3114)。
  colors: { ...V9_DEFAULT_COLORS, mikan, amber, gray: hai, dark: kogecha },
  // filled の部品の文字は地の明るさで黒か白にする。みかん色と琥珀色の地には黒い文字を載せる (設計書 10.2)。
  autoContrast: true,
  // 黒い文字に替える明るさ。Mantine 10 の既定 (0.2) では、白い文字で読めている地まで黒い文字になるので、9 の値にする。
  luminanceThreshold: 0.3,
  variantColorResolver,
  // 押せない部品の濃さ。色は global.css で灰色にする。
  disabledOpacity: 0.6,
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
    // 薄い塗りの Alert は地に警告やエラーの薄い色をそのまま敷き、見出しとアイコンをその色の文字にする。
    // Mantine 10 の既定は地をさらに薄めて枠を付け、見出しを本文の色にするので、見出しで種類を見分けにくい。
    Alert: Alert.extend({
      defaultProps: {
        get closeButtonLabel() {
          return i18next.t('app.close');
        },
      },
      vars: (mantineTheme, { color, variant = 'light', autoContrast }) => {
        if (variant !== 'light') {
          return { root: {} };
        }
        const colors = mantineTheme.variantColorResolver({
          color: color ?? mantineTheme.primaryColor,
          theme: mantineTheme,
          variant,
          autoContrast,
        });
        return {
          root: {
            '--alert-bg': colors.background,
            '--alert-bd': colors.border,
            '--alert-color': 'var(--mantine-color-bright)',
            '--alert-title-color': colors.color,
            '--alert-icon-color': colors.color,
          },
        };
      },
    }),
    // 縦に並べたとき、文字の右の空きまで押せるようにならないよう、文字の幅にとどめる。
    Anchor: Anchor.extend({ styles: { root: { width: 'fit-content', maxWidth: '100%' } } }),
    // Mantine の既定の名前は英語なので、支援技術で日本語の名前を読むようにする。文言を描くときに読む理由は Modal と同じ。
    Breadcrumbs: Breadcrumbs.extend({
      defaultProps: {
        get 'aria-label'() {
          return i18next.t('breadcrumbs.label');
        },
      },
    }),
    LoadingOverlay: LoadingOverlay.extend({
      defaultProps: {
        get loadingLabel() {
          return i18next.t('viewer.loading');
        },
      },
    }),
    // コードの欄を見分けられるよう、何桁目かを名前にする (#2626)。
    PinInput: PinInput.extend({
      defaultProps: {
        getInputProps: (index) => ({
          'aria-label': i18next.t('auth.secondFactor.totpDigit', { index: index + 1 }),
        }),
      },
    }),
    // ドロワーはスワイプでは閉じない。Mantine 10 の既定ではマウスのドラッグもスワイプとして扱うので、
    // 番組の説明を選んでコピーしようとすると、選べずに閉じる (#3114)。
    // × のボタンに名前を付ける理由は Modal と同じ。
    Drawer: Drawer.extend({
      defaultProps: {
        withSwipe: false,
        closeButtonProps: {
          get 'aria-label'() {
            return i18next.t('app.close');
          },
        },
      },
    }),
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
    // つまみは溝の太さの 2 倍にとどめ、プレイヤーの細い音量のスライダーで目立ちすぎないようにする。
    Slider: Slider.extend({
      vars: () => ({ root: { '--slider-thumb-size': 'calc(var(--slider-size) * 2)' } }),
    }),
    // 縞模様の行の色。Mantine の既定は、ダークテーマで dark[6] になり、カードの面と同じ色で縞が見えない。
    Table: Table.extend({
      defaultProps: {
        stripedColor: 'var(--kotatsu-table-striped)',
        // ポインターを載せた行の色。Mantine の既定は、ダークテーマでカードの面と同じ色になり、見えない。
        highlightOnHoverColor: 'var(--mantine-color-hover-strong)',
      },
    }),
  },
});

const futonVariables = {
  light: {
    '--mantine-color-body': '#fbf7ef',
    // 押せない部品の色。生成りに寄せた暖かい灰色にする。
    '--kotatsu-disabled': '#efe8dd',
    '--kotatsu-disabled-color': '#a89c8f',
    '--kotatsu-disabled-border': '#ddd3c5',
    '--kotatsu-disabled-thumb': hai[0],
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
    // 入力欄、チェックボックス、ラジオの枠。
    '--mantine-color-border-input': 'var(--kotatsu-control-border)',
    '--mantine-color-default-border': hai[4],
    // フォーカスの輪。みかん色は生成りの上で 3:1 に届かないので、濃いみかん色にする。
    '--kotatsu-focus-ring': mikan[9],
    '--mantine-color-focus-ring': 'var(--kotatsu-focus-ring)',
    '--kotatsu-track': hai[2],
    '--kotatsu-menu-hover': hai[1],
    '--kotatsu-option-hover': hai[0],
    '--kotatsu-table-striped': 'var(--mantine-color-gray-0)',
    // テーブルの見出しの行は、縞模様の行と色の濃さを変えて見分ける。
    '--kotatsu-table-header': hai[2],
  },
  dark: {
    '--mantine-color-body': kogecha[7],
    // カード、ポップオーバー、通知の面と、入力欄の地は、背景より一段明るくする。
    '--mantine-color-surface-page': kogecha[6],
    '--mantine-color-surface-input': kogecha[6],
    '--mantine-color-surface-sunken': kogecha[8],
    '--mantine-color-border': kogecha[4],
    '--mantine-color-default-border': kogecha[4],
    // 押せない部品の地は、カードの面 (dark[6]) と見分けられるよう、一段明るくする。
    '--kotatsu-disabled': kogecha[5],
    '--kotatsu-disabled-color': kogecha[3],
    '--kotatsu-disabled-border': kogecha[4],
    '--kotatsu-disabled-thumb': kogecha[3],
    // スライダーと進み具合の溝。
    '--kotatsu-track': kogecha[4],
    // メニューの項目のホバー。メニューの面 (dark[6]) より明るくする。
    '--kotatsu-menu-hover': kogecha[4],
    // 選択肢の一覧のホバー。一覧の面 (dark[6]) より暗くする。
    '--kotatsu-option-hover': kogecha[7],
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
    '--mantine-color-border-input': 'var(--kotatsu-control-border)',
    // 縞模様の行は、カードの面 (dark[6]) より一段明るくする。
    '--kotatsu-table-striped': kogecha[5],
    // ダークテーマの見出しの行は、カードの面より一段暗くする。
    '--kotatsu-table-header': kogecha[7],
  },
};

// Mantine 10 の既定では、面、枠、薄い塗りの濃さが変わり、カードが背景より暗くなる。
// Mantine に付属する 9 の配色をもとに、変える色だけを futon の値で上書きする (#3114)。
// この配色 (V9_DEFAULT_COLORS と v9CssVariablesResolver) は Mantine 11 で消えるので、11 に上げるときは、使っている値を futon にコピーする。
export const cssVariablesResolver: CSSVariablesResolver = (mantineTheme) => {
  const base = v9CssVariablesResolver(mantineTheme);
  const light: Record<string, string> = { ...base.light };
  const dark: Record<string, string> = { ...base.dark };
  for (const color of Object.keys(mantineTheme.colors)) {
    const prefix = `--mantine-color-${color}`;
    // 薄い塗りと背景のない部品 (subtle、transparent) で、文字の色を揃える。
    light[`${prefix}-subtle-color`] = `var(${prefix}-light-color)`;
    dark[`${prefix}-subtle-color`] = `var(${prefix}-light-color)`;
    // filled の文字の黒と白は、ライトテーマの濃さで決めて、ダークテーマでも同じにする。
    dark[`${prefix}-contrast`] = light[`${prefix}-contrast`] ?? 'var(--mantine-color-white)';
  }

  return {
    variables: base.variables,
    light: { ...light, ...futonVariables.light },
    dark: { ...dark, ...futonVariables.dark },
  };
};
