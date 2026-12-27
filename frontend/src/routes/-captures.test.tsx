import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createDemoEnvironment, createTestEnvironment, renderRoute } from '../test/route';
import { Route } from './captures';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

// searchInput は、キャプチャを探す欄。
function searchInput(): HTMLInputElement {
  return screen.getByRole('textbox', { name: '番組名、放送局名、字幕で検索' });
}

describe('CapturesPage', () => {
  test('URL の語で探し始める (#2146)', async () => {
    await renderRoute(Route, '/captures', '/captures?q=ニュース', createDemoEnvironment());

    expect(searchInput().value).toBe('ニュース');
  });

  test('打った語で URL を置き換え、語を消したら URL から外す (#2146)', async () => {
    const { router } = await renderRoute(Route, '/captures', '/captures', createDemoEnvironment());

    fireEvent.change(searchInput(), { target: { value: 'アニメ' } });
    await act(() => router.load());
    expect(router.state.location.search).toEqual({ q: 'アニメ' });

    fireEvent.change(searchInput(), { target: { value: ' ' } });
    await act(() => router.load());
    expect(router.state.location.search).toEqual({});
    // 空白を打った途中の値は、入力に残す。
    expect(searchInput().value).toBe(' ');
  });

  test('入力の外で URL の語が変わったら、入力を合わせる (#2146)', async () => {
    const { router } = await renderRoute(
      Route,
      '/captures',
      '/captures?q=ニュース',
      createDemoEnvironment(),
    );

    await act(() => router.navigate({ to: '/captures', search: {} }));

    expect(searchInput().value).toBe('');
  });

  test('探すのに失敗したら、再試行を出し、語を変えたら読み直す', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    let failing = true;
    const environment = createTestEnvironment((_, variables) =>
      failing && variables.keyword === 'a'
        ? new Error('failed')
        : {
            data: {
              capturesAvailable: true,
              captures: { edges: [], pageInfo: { hasNextPage: false, endCursor: null } },
            },
          },
    );
    await renderRoute(Route, '/captures', '/captures?q=a', environment);
    await screen.findByText(/^キャプチャを読めませんでした/);

    fireEvent.change(searchInput(), { target: { value: 'b' } });
    await waitFor(() => expect(screen.queryByText(/^キャプチャを読めませんでした/)).toBeNull());

    fireEvent.change(searchInput(), { target: { value: 'a' } });
    await screen.findByText(/^キャプチャを読めませんでした/);
    failing = false;
    fireEvent.click(screen.getByRole('button', { name: '再試行' }));
    await waitFor(() => expect(screen.queryByText(/^キャプチャを読めませんでした/)).toBeNull());
  });
});
