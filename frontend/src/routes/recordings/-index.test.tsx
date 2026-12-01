import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import { GraphQLError } from 'graphql';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createDemoEnvironment, renderRoute } from '../../test/route';
import { Route } from './index';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

type KeywordFilter = { text: string; regexp?: boolean | null };

// readable は、正規表現のキーワードがすべて読めるかを返す。
function readable(keywords: readonly KeywordFilter[] | null | undefined): boolean {
  return (keywords ?? []).every((keyword) => {
    if (keyword.regexp !== true) {
      return true;
    }
    try {
      new RegExp(keyword.text, 'u');

      return true;
    } catch {
      return false;
    }
  });
}

// recordingsRejectingBadRegexp は、本物のサーバーと同じく、読めない正規表現を BAD_USER_INPUT で拒む録画の一覧を返す。
// 読める条件では一致する録画のない一覧を返す。
function recordingsRejectingBadRegexp(args: { filter?: { keywords?: KeywordFilter[] | null } }) {
  if (!readable(args.filter?.keywords)) {
    throw new GraphQLError('error parsing regexp', { extensions: { code: 'BAD_USER_INPUT' } });
  }

  return { edges: [], pageInfo: { hasNextPage: false, endCursor: null } };
}

describe('RecordingsPage', () => {
  test('読めない正規表現で探しても、絞り込みのフォームを残し、修正して探し直せる (#2391)', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const environment = createDemoEnvironment({ recordings: recordingsRejectingBadRegexp });
    const { router } = await renderRoute(Route, '/recordings/', '/recordings', environment);
    await act(() =>
      router.navigate({
        to: '/recordings',
        search: {
          keywords: [{ text: '(', regexp: true, caseSensitive: false, fields: ['NAME'] }],
        },
      }),
    );

    expect(await screen.findByText(/検索の条件を受け付けられませんでした/)).toBeTruthy();
    const input = screen.getByDisplayValue('(');

    fireEvent.change(input, { target: { value: 'ニュース' } });
    fireEvent.click(screen.getByRole('button', { name: '絞り込む' }));

    expect(await screen.findByText('条件に一致する番組は見つかりませんでした')).toBeTruthy();
    expect(screen.queryByText(/検索の条件を受け付けられませんでした/)).toBeNull();
  });
});
