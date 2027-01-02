// タイムシフトの字幕検索の画面 (設計書 5.7、#3277) の、URL のクエリ。共有やブックマークで開き直したときに、同じ検索を出す。

import { parseCaptionKeywords, type CaptionKeyword } from '../recordings/listSearch';

// CaptionSearch は、検索の条件。既定の値は載せない。
export type CaptionSearch = {
  keywords?: CaptionKeyword[];
  // match は、キーワードの照合のしかた。既定 (ALL) は載せない。
  match?: 'ANY';
  // service は、絞り込むサービスの ID。なければ、タイムシフトで録っているすべてのサービスから探す。
  service?: string;
};

// parseCaptionSearch は、URL のクエリを読む。知らない値と、既定の値は破棄する。
export function parseCaptionSearch(search: Record<string, unknown>): CaptionSearch {
  const keywords = parseCaptionKeywords(search['keywords']);
  const service = search['service'];

  return {
    ...(keywords.length > 0 ? { keywords } : {}),
    // 照合のしかたは、キーワードがあるときだけ意味がある。
    ...(keywords.length > 0 && search['match'] === 'ANY' ? { match: 'ANY' as const } : {}),
    ...(typeof service === 'string' && service !== '' ? { service } : {}),
  };
}
