import { emptyKeyword, type KeywordRow } from '../conditions/form';

// maxSiteSearchQuery は、ヘッダーの検索で探せる語の長さ (文字数) の上限。tenban の上限と同じ。
export const maxSiteSearchQuery = 100;

// siteSearchKeywords は、ヘッダーの検索の語を空白 (全角の空白を含む) で区切り、語ごとに番組名のキーワードにする。
// tenban の siteSearch は、番組と録画をこのキーワードで探すので、番組検索と録画の一覧に渡すと、同じ結果を出せる (設計書 10.3)。
export function siteSearchKeywords(query: string): KeywordRow[] {
  return query
    .split(/\s+/)
    .filter((word) => word !== '')
    .map((text) => ({ ...emptyKeyword(), text }));
}

// FindSearch は、検索の結果の画面 (/find) の URL のクエリ。q は探す語、program は開いている番組の詳細の ID。
export type FindSearch = {
  q?: string;
  program?: string;
};

// parseFindSearch は、検索の結果の画面の URL のクエリを読む。知らない値は無視する。
export function parseFindSearch(search: Record<string, unknown>): FindSearch {
  const rawQuery = search['q'];
  // 数字だけの語は、ルーターが数として読むので、文字列に戻す。
  const q =
    typeof rawQuery === 'string' || typeof rawQuery === 'number' ? String(rawQuery) : undefined;
  const program = search['program'];

  return {
    ...(q !== undefined && q.trim() !== '' ? { q } : {}),
    ...(typeof program === 'string' && program !== '' ? { program } : {}),
  };
}
