import { act, cleanup, renderHook, screen, waitFor, within } from '@testing-library/react';
import { useEffect, useRef } from 'react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import '../../i18n';
import { createDemoEnvironment, renderRoute } from '../../test/route';
import { usePlayerTile } from '../../yunomi/playerTile';
import { useFullscreen } from '../../yunomi/useFullscreen';
import { Route } from './multi';

const { mounted, broken } = vi.hoisted(() => ({
  mounted: vi.fn<(serviceId: string) => void>(),
  // broken は、描けずにエラーになる局。
  broken: new Set<string>(),
}));

// 映像は jsdom で再生できないので、プレイヤーの、枚との受け渡しと全画面だけを描く。
vi.mock('../../yunomi/LivePlayer', () => ({
  LivePlayer: function FakePlayer({ source }: { source: { serviceId: string } }) {
    const tile = usePlayerTile();
    const box = useRef<HTMLDivElement>(null);
    const fullscreen = useFullscreen(box, tile?.fullscreenTarget);
    useEffect(() => {
      mounted(source.serviceId);
    }, [source.serviceId]);
    if (broken.has(source.serviceId)) {
      throw new Error('broken');
    }

    return (
      <div ref={box} data-testid="player" data-id={source.serviceId}>
        <button type="button" onClick={fullscreen.toggle}>
          {fullscreen.active ? '全画面を終える' : '全画面にする'}
        </button>
        <button type="button" onClick={() => tile?.tune('Service:3')}>
          局を替える
        </button>
      </div>
    );
  },
}));

const ids = () => screen.getAllByTestId('player').map((player) => player.dataset.id);
const playerOf = async (id: string) => {
  await waitFor(() => expect(ids()).toContain(id));

  return within(screen.getAllByTestId('player').find((player) => player.dataset.id === id)!);
};
const click = async (id: string, name: string) => {
  const button = (await playerOf(id)).getByRole('button', { name });
  await act(async () => button.click());
};

async function openTiles(...services: string[]) {
  await renderRoute(
    Route,
    '/live/multi',
    `/live/multi?services=${encodeURIComponent(services.join(','))}`,
    createDemoEnvironment(),
  );
  await waitFor(() => expect(ids()).toEqual(services));
}

let fullscreenElement: Element | null = null;

function setFullscreen(element: Element | null) {
  fullscreenElement = element;
  document.dispatchEvent(new Event('fullscreenchange'));
}

beforeEach(() => {
  mounted.mockClear();
  broken.clear();
  // ブラウザは、全画面の要素が文書から外れると、全画面を解く。
  Object.defineProperty(document, 'fullscreenElement', {
    configurable: true,
    get: () => (fullscreenElement?.isConnected === true ? fullscreenElement : null),
  });
  Object.defineProperty(document, 'fullscreenEnabled', { configurable: true, value: true });
  Object.defineProperty(document, 'exitFullscreen', {
    configurable: true,
    value: () => Promise.resolve(setFullscreen(null)),
  });
  Object.defineProperty(HTMLElement.prototype, 'requestFullscreen', {
    configurable: true,
    value(this: HTMLElement) {
      return Promise.resolve(setFullscreen(this));
    },
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  fullscreenElement = null;
  for (const name of ['fullscreenElement', 'fullscreenEnabled', 'exitFullscreen']) {
    Reflect.deleteProperty(document, name);
  }
  Reflect.deleteProperty(HTMLElement.prototype, 'requestFullscreen');
});

describe('並べた画面 (#2925)', () => {
  test.each([
    { mode: '全画面の API', enabled: true },
    { mode: 'ウィンドウいっぱいの表示', enabled: false },
  ])('1 枚を全画面にして局を替えても、全画面のままにする ($mode)', async ({ enabled }) => {
    Object.defineProperty(document, 'fullscreenEnabled', { configurable: true, value: enabled });
    await openTiles('Service:1', 'Service:2');

    await click('Service:1', '全画面にする');
    await click('Service:1', '局を替える');
    const tuned = await playerOf('Service:3');
    expect(tuned.getByRole('button', { name: '全画面を終える' })).toBeTruthy();
    expect(
      (await playerOf('Service:2')).getByRole('button', { name: '全画面にする' }),
    ).toBeTruthy();

    await click('Service:3', '全画面を終える');
    expect(tuned.getByRole('button', { name: '全画面にする' })).toBeTruthy();
  });

  test.each([
    { mode: '全画面の API', enabled: true },
    { mode: 'ウィンドウいっぱいの表示', enabled: false },
  ])(
    '全画面のまま替えた局を読めなければ、エラーと、全画面を終えるボタンを出す ($mode)',
    async ({ enabled }) => {
      vi.spyOn(console, 'error').mockImplementation(() => {});
      Object.defineProperty(document, 'fullscreenEnabled', { configurable: true, value: enabled });
      broken.add('Service:3');
      await openTiles('Service:1', 'Service:2');
      await click('Service:1', '全画面にする');
      await click('Service:1', '局を替える');

      // 全画面の間は、data-fullscreen を付けた要素の中だけが見える。
      const error = await screen.findByText(
        '読み込めませんでした。時間をおいてやり直してください。',
      );
      const shown = error.closest<HTMLElement>('[data-fullscreen]');
      expect(shown).not.toBeNull();
      expect(within(shown!).getByRole('button', { name: '再試行' })).toBeTruthy();

      await act(async () => within(shown!).getByRole('button', { name: '全画面を終える' }).click());
      expect(error.closest('[data-fullscreen]')).toBeNull();
      expect(screen.queryByRole('button', { name: '全画面を終える' })).toBeNull();
    },
  );

  test('ウィンドウいっぱいに広げたまま替えた局を読めず、その枚を外したら、広げた状態を残さない', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {});
    Object.defineProperty(document, 'fullscreenEnabled', { configurable: true, value: false });
    broken.add('Service:3');
    await openTiles('Service:1', 'Service:2');

    await click('Service:1', '全画面にする');
    await click('Service:1', '局を替える');
    await waitFor(() => expect(ids()).toEqual(['Service:2']));
    await act(async () => screen.getAllByRole('button', { name: 'この映像を閉じる' })[0]!.click());
    await waitFor(() =>
      expect(screen.getAllByRole('button', { name: 'この映像を閉じる' })).toHaveLength(1),
    );

    // 並べていないプレイヤーは、どの要素を広げていても、全画面とみなす。
    const { result } = renderHook(() => useFullscreen({ current: null }));
    await waitFor(() => expect(result.current.active).toBe(false));
  });

  test('局を替えたら、その枚のプレイヤーだけを作り直す', async () => {
    await openTiles('Service:1', 'Service:2');
    mounted.mockClear();

    await click('Service:1', '局を替える');
    await waitFor(() => expect(ids()).toEqual(['Service:3', 'Service:2']));
    expect(mounted.mock.calls).toEqual([['Service:3']]);
  });

  test('局を替えた後に前の枚を外しても、後ろの枚を作り直さない', async () => {
    await openTiles('Service:1', 'Service:2');
    await click('Service:1', '局を替える');
    await waitFor(() => expect(ids()).toEqual(['Service:3', 'Service:2']));
    mounted.mockClear();

    await act(async () => screen.getAllByRole('button', { name: 'この映像を閉じる' })[0]!.click());
    await waitFor(() => expect(ids()).toEqual(['Service:2']));
    expect(mounted).not.toHaveBeenCalled();
  });
});
