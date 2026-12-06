import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createDemoEnvironment, renderRoutes } from '../test/route';
import { Route as DetailRoute } from './recordings/$recordingId';
import { Route as ListRoute } from './recordings/index';

afterEach(cleanup);

describe('録画の詳細から一覧へ戻る (#2538)', () => {
  test('一覧から開いた詳細の「戻る」は、履歴で一覧の項目へ戻り、開いた録画にフォーカスを戻す', async () => {
    const { router } = await renderRoutes(
      [
        [ListRoute, '/recordings/'],
        [DetailRoute, '/recordings/$recordingId'],
      ],
      '/recordings',
      createDemoEnvironment(),
    );
    const cards = await screen.findAllByRole('link', { name: /./ });
    const card = cards.find((link) => link.hasAttribute('data-recording-id'));
    expect(card).toBeDefined();
    const id = card!.getAttribute('data-recording-id');

    fireEvent.click(card!);
    const back = await screen.findByRole('link', { name: '録画の一覧に戻る' });
    expect(router.state.location.state.__TSR_index).toBe(1);

    fireEvent.click(back);

    // 新しく移らず、一覧の項目 (位置 0) へ履歴で戻る。
    await waitFor(() => expect(router.state.location.pathname).toBe('/recordings'));
    expect(router.state.location.state.__TSR_index).toBe(0);
    await waitFor(() => expect(document.activeElement?.getAttribute('data-recording-id')).toBe(id));

    // 一度戻したら忘れる。進んでからもう一度戻っても、フォーカスを奪わない。
    (document.activeElement as HTMLElement).blur();
    act(() => router.history.forward());
    await screen.findByRole('link', { name: '録画の一覧に戻る' });
    act(() => router.history.back());
    await waitFor(() => expect(router.state.location.pathname).toBe('/recordings'));
    await act(() => new Promise((resolve) => setTimeout(resolve, 100)));
    expect(document.activeElement).toBe(document.body);
  });

  test('URL を直接開いた詳細の「戻る」は、今までどおり一覧へ新しく移る', async () => {
    const environment = createDemoEnvironment();
    const { router } = await renderRoutes(
      [
        [ListRoute, '/recordings/'],
        [DetailRoute, '/recordings/$recordingId'],
      ],
      '/recordings',
      environment,
    );
    const card = (await screen.findAllByRole('link', { name: /./ })).find((link) =>
      link.hasAttribute('data-recording-id'),
    )!;
    const href = card.getAttribute('href')!;
    // 一覧を経ずに、詳細の URL へ移る。
    await act(() => router.navigate({ href }));
    fireEvent.click(await screen.findByRole('link', { name: '録画の一覧に戻る' }));

    await waitFor(() => expect(router.state.location.pathname).toBe('/recordings'));
    expect(router.state.location.state.__TSR_index).toBe(2);
  });
});
