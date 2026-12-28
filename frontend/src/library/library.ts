// ライブラリ (録画として登録していない TS のフォルダ) のファイラーと再生の画面で使う計算 (設計書 5.8)。

import { cmSectionAt, type CmSection } from '../yunomi/cmSkip';
import { playableStart } from '../yunomi/reconnect';
import { resumePosition } from '../yunomi/resume';
import type { CmOpening } from '../yunomi/useCmSkip';

// LibrarySearch は、ファイラーと再生の画面の URL のクエリ。library はライブラリの名前、path はライブラリの中の / 区切りのパス。
// ファイラーでは、library を省くとライブラリの一覧を、path を省くとライブラリの根元を出す。q は、path の下を名前で探す語 (#1902)。
export type LibrarySearch = { library?: string; path?: string; q?: string };

// parseLibrarySearch は、URL のクエリを読む。文字列でない値は破棄する。
export function parseLibrarySearch(search: Record<string, unknown>): LibrarySearch {
  const library =
    typeof search.library === 'string' && search.library !== '' ? search.library : undefined;
  const path = typeof search.path === 'string' && search.path !== '' ? search.path : undefined;
  const q = typeof search.q === 'string' && search.q.trim() !== '' ? search.q : undefined;

  return {
    ...(library === undefined ? {} : { library }),
    ...(path === undefined ? {} : { path }),
    ...(q === undefined || library === undefined ? {} : { q }),
  };
}

// Crumb は、パンくずの 1 階層。path は、そのディレクトリのライブラリの中のパス (根元は空)。
export type Crumb = { name: string; path: string };

// breadcrumbs は、ディレクトリ path (根元は空) の、根元から自分までのパンくずを返す。根元の名前はライブラリの名前にする。
// names は、サーバーが返した階層ごとの名前 (LibraryDirectory.names)。Google Drive では、パスに使えない文字を
// 置き換える前の名前なので、名前はこれで出す。
// 足りなければ、階層をそのまま名前にする。
export function breadcrumbs(library: string, path: string, names: readonly string[] = []): Crumb[] {
  const crumbs: Crumb[] = [{ name: library, path: '' }];
  const parts = path === '' ? [] : path.split('/');
  parts.forEach((part, i) => {
    crumbs.push({ name: names[i] ?? part, path: parts.slice(0, i + 1).join('/') });
  });

  return crumbs;
}

// libraryNamePattern は、ライブラリの名前の規則。保存先プールの ID と同じ (英小文字、数字、-、_ で、英小文字か数字で始まる、63 文字まで)。
const libraryNamePattern = /^[a-z0-9][a-z0-9_-]{0,62}$/;

// libraryNameProblem は、ライブラリの名前 name の問題を返す。規則に合わなければ 'format' を、taken (ほかのライブラリの名前) と
// 重なれば 'taken' を、問題がなければ null を返す。保存先プールと重なるかは、サーバーが確認する。
export function libraryNameProblem(
  name: string,
  taken: readonly string[],
): 'format' | 'taken' | null {
  if (!libraryNamePattern.test(name)) {
    return 'format';
  }

  return taken.includes(name) ? 'taken' : null;
}

// suggestLibraryName は、Google Drive のフォルダの名前から、ライブラリの名前の案を作る (#1902)。ライブラリの名前は、保存先プールの ID と
// 同じ規則 (英小文字、数字、-、_ で、英小文字か数字で始まる、63 文字まで) にする。使えない文字は - にし、何も残らなければ drive にする。
export function suggestLibraryName(name: string): string {
  const slug = name
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, '-')
    .replace(/^[-_]+/, '')
    .slice(0, 63)
    .replace(/-+$/, '');

  return slug === '' ? 'drive' : slug;
}

// parentPath は、パス path の親のディレクトリのパスを返す。根元の中なら空。
export function parentPath(path: string): string {
  const at = path.lastIndexOf('/');

  return at < 0 ? '' : path.slice(0, at);
}

// FileIndex は、ファイルのシークのインデックスの進み具合 (LibraryFile.index)。
export type FileIndex = {
  complete: boolean;
  seekableSeconds: number;
  durationSeconds: number | null | undefined;
};

// fileDuration は、シークバーに出す長さ (秒) を返す。インデックスがまだなければ、長さが分からないので 0。
export function fileDuration(index: FileIndex): number {
  return index.durationSeconds ?? 0;
}

// seekLimit は、シークできる所 (秒) を返す。インデックスを作り終えていれば長さまで、作っている途中なら、インデックスのできた最後の I フレームまで。
// 配信は、求めた位置の手前の I フレームから流すので、インデックスのできた所より先を求めると、そこまで変換せずに読み進めることになる。
export function seekLimit(index: FileIndex): number {
  return index.complete ? fileDuration(index) : index.seekableSeconds;
}

// clampSeek は、シークの先 target を、0 からシークできる所までに収める。
export function clampSeek(target: number, index: FileIndex): number {
  return Math.min(Math.max(target, 0), seekLimit(index));
}

// libraryResumePosition は、保存した再生位置 savedMs (ミリ秒) から、再生を始める位置 (秒) を返す。録画と同じく少し戻して始め、
// 終わりの近くまで見ていたら最初から再生する。インデックスがまだ届いていなければ、届いた所までにする。
export function libraryResumePosition(savedMs: number | null, index: FileIndex): number {
  const duration = fileDuration(index);
  if (duration <= 0) {
    return 0;
  }

  return clampSeek(resumePosition(savedMs, duration), index);
}

// libraryOpening は、再生を始める位置を決める。start は URL で渡された位置 (秒) で、なければ保存した再生位置 savedMs (ミリ秒) から始める。
// cmSpans は、自動で飛ばす CM の区間 (続いた区間をまとめたもの)。自動で飛ばさない設定なら空にする。
// 録画と同じく、URL で位置を渡されずに開いた位置が CM の中なら、最初から CM の終わりを求める (#1512)。
export function libraryOpening(
  start: number | undefined,
  savedMs: number | null,
  index: FileIndex,
  cmSpans: readonly CmSection[],
): CmOpening {
  const opened =
    start === undefined ? libraryResumePosition(savedMs, index) : clampSeek(start, index);
  const span = start === undefined ? cmSectionAt(cmSpans, opened) : null;
  const at = span === null ? opened : clampSeek(span.to, index);

  return {
    // 終わりの直前から読むと、映像のフレームが届かずに失敗するので、映像が入るだけ手前から始める (#1576)。
    at: index.complete ? playableStart(at, fileDuration(index)) : at,
    skipped: span !== null,
    // 続きから開いたかは、CM の終わりを求める前の位置で決める。保存した位置があっても、始まりか終わりの近くなら先頭から開く。
    resumed: start === undefined && opened > 0,
  };
}
