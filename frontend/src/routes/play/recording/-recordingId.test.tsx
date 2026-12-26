import { act, cleanup, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createDemoEnvironment, createFailingEnvironment, renderRoute } from '../../../test/route';
import { Route } from './$recordingId';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('recordings PlayPage', () => {
  test('エラーの後に別の録画へ移ると、エラーの表示を消して読み直す (#1453)', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    // 1 つ目は読み込みに失敗する。2 つ目は、応答を返さず読み込み中のままにする。
    const { environment, requested } = createFailingEnvironment('Recording:1');
    const { router } = await renderRoute(
      Route,
      '/play/recording/$recordingId',
      '/play/recording/Recording:1',
      environment,
    );
    expect(
      await screen.findByText('読み込めませんでした。時間をおいてやり直してください。'),
    ).toBeTruthy();

    await act(() =>
      router.navigate({
        to: '/play/recording/$recordingId',
        params: { recordingId: 'Recording:2' },
      }),
    );

    expect(screen.queryByText('読み込めませんでした。時間をおいてやり直してください。')).toBeNull();
    expect(requested.some((variables) => variables.includes('Recording:2'))).toBe(true);
  });

  test('右の枠に番組表の見出しを出し、先頭で開く', { timeout: 20000 }, async () => {
    // 録画の ID は、デモで録画済みの最初のもの。
    let recordingId = '';
    const environment = createDemoEnvironment((root) => {
      const edges = (
        root.recordings as (args: { first: number }) => { edges: { node: { id: string } }[] }
      )({
        first: 1,
      }).edges;
      recordingId = edges[0]!.node.id;

      return {};
    });
    await renderRoute(
      Route,
      '/play/recording/$recordingId',
      `/play/recording/${encodeURIComponent(recordingId)}`,
      environment,
    );

    await screen.findByRole('radiogroup', { name: '右側に出す一覧' });
    const guide = await screen.findByRole('radio', { name: '番組表' });

    expect((guide as HTMLInputElement).checked).toBe(true);
  });
});
