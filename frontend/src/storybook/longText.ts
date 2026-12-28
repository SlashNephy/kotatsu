// 長い文字列で部品が崩れないことを検査する Story (#2967) に使う文字列。どれも架空のもの。
// 日本語はどこでも折り返せるので、折り返せない英字の並びも入れる。放送と同じく全角で書くと、画面では半角になる。
const unbroken = 'ＫＯＴＡＴＳＵ'.repeat(6);

// longProgramNames は、長い番組名。囲み文字の多いもの、折り返せない英字の並び、長い日本語を並べる。
export const longProgramNames = [
  `${unbroken}　＃１２🈑🈞`,
  '冬の夜長のこたつ会議　みかんの皮をむきながら語り合う二時間半の生放送スペシャル　全国のこたつから集まった投稿を一挙に紹介🈟🈑🈓🈔🅍🈞🈡',
  `こたつ研究所${unbroken}🈟🈑🈓🈔🅍🈞🈡`,
] as const;

// longProgramNamesWithoutMarks は、囲み文字のない長い番組名。
export const longProgramNamesWithoutMarks = [
  unbroken,
  '冬の夜長のこたつ会議　みかんの皮をむきながら語り合う二時間半の生放送スペシャル　全国のこたつから集まった投稿を一挙に紹介',
] as const;

// longServiceNames は、長い局名。
export const longServiceNames = [
  `${unbroken}１`,
  'こたつテレビジョン放送ぬくぬく総合サブチャンネル第二',
] as const;

// longTagNames は、長い録画のタグ。
export const longTagNames = [
  unbroken,
  'こたつに入ってみかんを食べながら家族みんなで見る番組',
  'あとで見る',
] as const;

// cycle は、values を繰り返して並べたときの index 番目を返す。
export function cycle<T>(values: readonly T[], index: number): T {
  return values[index % values.length]!;
}
