import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import { type ReactNode, useEffect, useRef, useSyncExternalStore } from 'react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import type { DemoRoot } from '../demo';
import { Route } from '../routes/play/live/$serviceId';
import { createDemoEnvironment, renderRoute } from '../test/route';

// device は、テストごとに変える状態。playable は、サービスの映像の再生が始まるか。
const device = vi.hoisted(() => ({ playable: true }));

vi.mock('./capabilities', () => ({
  detectCapabilities: () => ({
    convert: true,
    hls: false,
    hevc: false,
    hevcUhd: false,
    decode: false,
  }),
}));

// 映像のプレイヤーは、開いたらすぐに再生を始めるものに替え、操作バーだけをそのまま描く。
vi.mock('./TsPlayer', () => ({
  TsPlayer: ({ controls, onLoaded }: { controls: ReactNode; onLoaded: () => void }) => {
    const loaded = useRef(onLoaded);
    useEffect(() => {
      if (device.playable) {
        loaded.current();
      }
    }, []);

    return controls;
  },
}));

// epg は、EPG が変わった回数。notify で、変わったことを画面に通知する。
const epg = vi.hoisted(() => {
  const listeners = new Set<() => void>();

  return {
    count: 0,
    subscribe: (listener: () => void) => {
      listeners.add(listener);

      return () => listeners.delete(listener);
    },
    notify() {
      this.count += 1;
      listeners.forEach((listener) => listener());
    },
  };
});
vi.mock('../changes/DataChanges', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../changes/DataChanges')>()),
  useDataChanges: () => useSyncExternalStore(epg.subscribe, () => epg.count),
}));

const openedAt = Date.parse('2026-12-23T18:15:00+09:00');
const origin = '/play/live/Service:1024';
const target = '/play/live/Service:1032';

// at は、画面を開いてから minutes 分後の時刻。
const at = (minutes: number) => new Date(openedAt + minutes * 60_000).toISOString();

// Slot は、番組の ID と、画面を開いてから何分後に始まり、終わるか。
type Slot = { id: string; from: number; to: number };

// schedule は、テストの番組表。画面を開いてから 10 分後に、Service:1024 の relayed が終わり、Service:1032 の continued に続く。
type Schedule = { origin: Slot[]; target: Slot[] };
const usual: Schedule = {
  origin: [
    { id: 'Program:relayed', from: -60, to: 10 },
    { id: 'Program:after', from: 10, to: 90 },
  ],
  target: [
    { id: 'Program:before', from: -60, to: 10 },
    { id: 'Program:continued', from: 10, to: 40 },
    { id: 'Program:last', from: 40, to: 90 },
  ],
};

type GuideArgs = { from: string; to: string; services?: string[] | null };

// openLive は、イベントリレーする番組を放送しているサービスのライブ視聴の画面を開く。schedule は、今の番組表を返す。
async function openLive(schedule: () => Schedule = () => usual) {
  // 開いたときに決める読み直しの時刻も早送りできるよう、開く前から時計を差し替える。
  vi.useFakeTimers({ now: openedAt, shouldAdvanceTime: true });
  const environment = createDemoEnvironment((root: DemoRoot) => ({
    guide: (args: GuideArgs) => {
      const rows = (root['guide'] as (args: GuideArgs) => { programs: object[] }[])(args);
      const service = args.services?.[0];
      if (service !== 'Service:1024' && service !== 'Service:1032') {
        return rows;
      }
      const now = schedule();
      const continued = now.target.find((slot) => slot.id === 'Program:continued');
      const relayedTo = [
        {
          service: (root['node'] as (args: { id: string }) => object)({ id: 'Service:1032' }),
          program:
            continued === undefined ? null : { id: continued.id, startAt: at(continued.from) },
        },
      ];

      return rows.map((row) => ({
        ...row,
        programs: (service === 'Service:1024' ? now.origin : now.target)
          .map((slot) => ({
            ...row.programs[0],
            id: slot.id,
            name: slot.id,
            startAt: at(slot.from),
            endAt: at(slot.to),
            endUndecided: false,
            relayedTo: slot.id === 'Program:relayed' ? relayedTo : [],
          }))
          .filter((program) => program.startAt < args.to && args.from < program.endAt),
      }));
    },
  }));
  const { router } = await renderRoute(Route, '/play/live/$serviceId', origin, environment);
  await screen.findByRole('button', { name: '設定' });

  return router;
}

// elapse は、画面を開いてから minutes 分後まで進める。待つタイマーを描き直しのたびに決め直すので、少しずつ進める。
async function elapse(minutes: number) {
  while (Date.now() < openedAt + minutes * 60_000) {
    await act(() => vi.advanceTimersByTimeAsync(10_000));
  }
}

// pathOf は、今の画面のパス。移り方によって : が符号化されるので、戻してそろえる。
const pathOf = (router: Awaited<ReturnType<typeof openLive>>) =>
  decodeURIComponent(router.state.location.pathname);

async function openSleepTimer() {
  fireEvent.click(screen.getByRole('button', { name: '設定' }));

  return screen.findByRole('combobox', { name: 'スリープタイマー' });
}

async function chooseSleep(name: string) {
  fireEvent.click(await openSleepTimer());
  fireEvent.click(await screen.findByRole('option', { name }));
}

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  localStorage.clear();
  device.playable = true;
});

describe('イベントリレーでリレー先へ移ったときのスリープタイマー', () => {
  test('時間で止める選択は、選んだときに決めた時刻に止める', async () => {
    const router = await openLive();
    await chooseSleep('30 分後に止める');

    await elapse(29);
    expect(pathOf(router)).toBe(target);

    await elapse(31);
    expect(pathOf(router)).toBe('/live');
  });

  test('「この番組が終わったら止める」は、リレー先の番組の終わりに止める', async () => {
    const router = await openLive();
    await chooseSleep('この番組が終わったら止める');

    await elapse(39);
    expect(pathOf(router)).toBe(target);

    await elapse(41);
    expect(pathOf(router)).toBe('/live');
  });

  test('移った直後に、リレー先でもとから放送していた番組が残っていても、リレー先の番組の終わりに止める', async () => {
    const overrun: Schedule = {
      ...usual,
      target: usual.target.map((slot) =>
        slot.id === 'Program:before' ? { ...slot, to: 12 } : slot,
      ),
    };
    const router = await openLive(() => overrun);
    await chooseSleep('この番組が終わったら止める');

    await elapse(39);
    expect(pathOf(router)).toBe(target);

    await elapse(41);
    expect(pathOf(router)).toBe('/live');
  });

  test('終わりの予定が早まってリレー先へ移っても、画面を開いたときに放送していた番組を、見ていた番組とみなさない', async () => {
    const target: Slot[] = [
      { id: 'Program:old', from: -60, to: 5 },
      { id: 'Program:before', from: 5, to: 12 },
      ...usual.target.slice(1),
    ];
    let schedule: Schedule = { origin: [{ id: 'Program:relayed', from: -60, to: 60 }], target };
    const router = await openLive(() => schedule);
    await chooseSleep('この番組が終わったら止める');
    await elapse(9);
    schedule = { ...usual, target };
    act(() => epg.notify());

    await elapse(39);
    expect(pathOf(router)).toBe('/play/live/Service:1032');

    await elapse(41);
    expect(pathOf(router)).toBe('/live');
  });

  test('リレー先から戻った番組が延びたら、小さなプレイヤーを経て履歴の状態が消えた後も、番組の終わりで止める', async () => {
    let schedule = usual;
    const router = await openLive(() => schedule);
    await elapse(10.3);
    expect(pathOf(router)).toBe(target);
    fireEvent.click(screen.getByRole('button', { name: /に戻る$/ }));
    schedule = {
      ...usual,
      origin: [
        { id: 'Program:relayed', from: -60, to: 20 },
        { id: 'Program:after', from: 20, to: 90 },
      ],
    };
    await elapse(11);
    act(() => epg.notify());
    await act(() =>
      router.navigate({ to: '/play/live/$serviceId', params: { serviceId: 'Service:1024' } }),
    );
    await elapse(12);
    await chooseSleep('この番組が終わったら止める');

    await elapse(19);
    expect(pathOf(router)).toBe(origin);

    await elapse(21.5);
    expect(pathOf(router)).toBe('/live');
  });

  test('リレー先の番組が EPG に出るのを待っている間は止めず、移った先の番組の終わりに止める', async () => {
    let schedule: Schedule = { ...usual, target: usual.target.slice(0, 1) };
    const router = await openLive(() => schedule);
    await chooseSleep('この番組が終わったら止める');

    await elapse(12);
    expect(pathOf(router)).toBe(origin);

    schedule = usual;
    act(() => epg.notify());
    await elapse(39);
    expect(pathOf(router)).toBe(target);

    await elapse(41);
    expect(pathOf(router)).toBe('/live');
  });

  test('リレー先の番組が EPG に出ないまま待つ時間を過ぎたら、番組が終わったものとして止める', async () => {
    const router = await openLive(() => ({ ...usual, target: usual.target.slice(0, 1) }));
    await chooseSleep('この番組が終わったら止める');

    await elapse(19);
    expect(pathOf(router)).toBe(origin);

    await elapse(21);
    expect(pathOf(router)).toBe('/live');
  });

  test('リレー先で再生が始まらずに戻っても、時間で止める選択は、選んだときに決めた時刻に止める', async () => {
    const router = await openLive();
    await chooseSleep('30 分後に止める');
    device.playable = false;

    await elapse(29);
    expect(pathOf(router)).toBe(origin);

    await elapse(31);
    expect(pathOf(router)).toBe('/live');
  });

  test('リレー先で再生が始まらなければ、「この番組が終わったら止める」は、番組が終わったものとして止める', async () => {
    const router = await openLive();
    await chooseSleep('この番組が終わったら止める');
    device.playable = false;

    await elapse(11);

    expect(pathOf(router)).toBe('/live');
  });

  test('利用者が元のサービスへ戻ったら、切った状態から始める', async () => {
    const router = await openLive();
    await chooseSleep('30 分後に止める');
    await elapse(10.3);
    expect(pathOf(router)).toBe(target);

    fireEvent.click(screen.getByRole('button', { name: /に戻る$/ }));
    await elapse(35);

    expect(pathOf(router)).toBe(origin);
    expect((await openSleepTimer()).getAttribute('value')).toBe('切る');
  });

  test.each(['30 分後に止める', 'この番組が終わったら止める'])(
    '「%s」で止まった後に、履歴でリレー先へ戻ったら、切った状態から始める',
    async (choice) => {
      const router = await openLive();
      await chooseSleep(choice);
      await elapse(41);
      expect(pathOf(router)).toBe('/live');

      act(() => router.history.back());
      await elapse(45);

      expect(pathOf(router)).toBe(target);
      expect((await openSleepTimer()).getAttribute('value')).toBe('切る');
    },
  );
});
