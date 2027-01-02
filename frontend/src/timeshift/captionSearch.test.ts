import { describe, expect, test } from 'vitest';

import { parseCaptionSearch } from './captionSearch';

const keyword = { text: 'みかん', regexp: false, caseSensitive: false };

describe('parseCaptionSearch', () => {
  test.each([
    { name: '空のクエリは探さない', search: {}, want: {} },
    {
      name: '知っている値を読む',
      search: { keywords: [keyword], match: 'ANY', service: 'Service:1' },
      want: { keywords: [keyword], match: 'ANY', service: 'Service:1' },
    },
    {
      name: '既定の照合のしかたは載せない',
      search: { keywords: [keyword], match: 'ALL' },
      want: { keywords: [keyword] },
    },
    {
      name: '語のない行と、それだけに掛かる照合のしかたは破棄し、放送局は残す',
      search: { keywords: [{ ...keyword, text: ' ' }], match: 'ANY', service: 'Service:1' },
      want: { service: 'Service:1' },
    },
    {
      name: '形の違う値は破棄する',
      search: { keywords: 'みかん', match: 1, service: ['Service:1'] },
      want: {},
    },
  ])('$name', ({ search, want }) => {
    expect(parseCaptionSearch(search)).toEqual(want);
  });
});
