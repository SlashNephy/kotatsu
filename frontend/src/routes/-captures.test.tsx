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

// captureEdge は、番組名が programName のキャプチャ。
function captureEdge(id: string, programName: string) {
  return {
    node: {
      __typename: 'Capture',
      id,
      imageUrl: `/captures/${id}.jpg`,
      serviceName: 'こたつテスト1',
      programName,
      recordingId: null,
      position: null,
      libraryFile: null,
      broadcastAt: '2026-12-01T12:00:00Z',
    },
    cursor: id,
  };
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

  test('続きの読み込みに失敗した後、別の語で探して読めたら、失敗の表示を消す', async () => {
    const environment = createTestEnvironment((_, variables) => {
      if (variables.after != null) {
        return new Error('failed');
      }
      const searching = variables.keyword != null;

      return {
        data: {
          capturesAvailable: true,
          captures: {
            edges: [
              searching
                ? captureEdge('Capture:2', '縁側の午後')
                : captureEdge('Capture:1', 'こたつ探偵'),
            ],
            pageInfo: { hasNextPage: !searching, endCursor: searching ? null : 'Capture:1' },
          },
        },
      };
    });
    await renderRoute(Route, '/captures', '/captures', environment);
    await screen.findByText('こたつ探偵');
    fireEvent.click(screen.getByRole('button', { name: 'さらに読み込む' }));
    await screen.findByText('キャプチャを読めませんでした。時間をおいてやり直してください。');

    fireEvent.change(searchInput(), { target: { value: '縁側' } });
    await screen.findByText('縁側の午後');
    expect(
      screen.queryByText('キャプチャを読めませんでした。時間をおいてやり直してください。'),
    ).toBeNull();

    // 前の語に戻しても、前の失敗は出さない。
    fireEvent.change(searchInput(), { target: { value: '' } });
    await screen.findByText('こたつ探偵');
    expect(
      screen.queryByText('キャプチャを読めませんでした。時間をおいてやり直してください。'),
    ).toBeNull();
  });

  test('画像の保存に失敗した後、やり直して保存できたら、失敗の表示を消す', async () => {
    const environment = createTestEnvironment(() => ({
      data: {
        capturesAvailable: true,
        captures: {
          edges: [captureEdge('Capture:1', 'こたつ探偵')],
          pageInfo: { hasNextPage: false, endCursor: null },
        },
      },
    }));
    const fetchImage = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(new Response(null, { status: 500 }))
      .mockResolvedValue(new Response('image'));
    const saved = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockReturnValue();
    vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:capture');
    await renderRoute(Route, '/captures', '/captures', environment);
    const save = await screen.findByRole('button', { name: '保存' });

    fireEvent.click(save);
    await screen.findByText('画像を読めませんでした。時間をおいてやり直してください。');

    fireEvent.click(save);
    await waitFor(() => expect(saved).toHaveBeenCalledOnce());
    expect(fetchImage).toHaveBeenCalledTimes(2);
    expect(
      screen.queryByText('画像を読めませんでした。時間をおいてやり直してください。'),
    ).toBeNull();
  });
});
