import { notifications } from '@mantine/notifications';
import { cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createDemoEnvironment, renderRoute } from '../test/route';
import { Route } from '../routes/index';

afterEach(() => {
  cleanup();
  notifications.clean();
});

// shownCount は、ホームが続きから見るに並べる数。
const shownCount = 6;

// environmentWithEight は、途中まで見た録画が 8 件あるホームの環境を返す。clear は、再生位置を消すときに呼ぶ。
function environmentWithEight(clear: () => void = () => undefined) {
  return createDemoEnvironment((root) => {
    const recordings = root['recordings'] as (args: object) => {
      edges: { node: { id: string } }[];
    };
    const all = recordings({ first: 8, order: 'NEWEST_FIRST' }).edges.map(({ node }) => ({
      ...node,
      __typename: 'Recording',
    }));
    const cleared = new Set<string>();

    return {
      continueWatching: ({ first }: { first: number }) =>
        all.filter(({ id }) => !cleared.has(id)).slice(0, first),
      clearWatchPosition: ({ id }: { id: string }) => {
        clear();
        cleared.add(id);

        return all.find((item) => item.id === id);
      },
    };
  });
}

function removeButtons() {
  return screen.queryAllByRole('button', { name: /を「続きから見る」から削除$/ });
}

describe('続きから見るの録画のカード (#1074)', () => {
  test('外したら、並べきれていなかった録画を補う', async () => {
    await renderRoute(Route, '/', '/', environmentWithEight());
    await waitFor(() => expect(removeButtons()).toHaveLength(shownCount));
    const labels = () => removeButtons().map((button) => button.getAttribute('aria-label'));
    const before = labels();

    fireEvent.click(removeButtons()[0]!);

    // 先頭を外した分だけ詰め、最後に 1 件を足す。
    await waitFor(() => {
      expect(labels()).toHaveLength(shownCount);
      expect(labels().slice(0, -1)).toEqual(before.slice(1));
    });
  });

  test('外すのに失敗したら、カードを残して伝える', async () => {
    const environment = environmentWithEight(() => {
      throw new Error('failed');
    });
    await renderRoute(Route, '/', '/', environment);
    await waitFor(() => expect(removeButtons()).toHaveLength(shownCount));

    fireEvent.click(removeButtons()[0]!);

    expect(await screen.findByText(/操作できませんでした/)).toBeTruthy();
    expect(removeButtons()).toHaveLength(shownCount);
  });
});
