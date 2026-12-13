import { act, cleanup, renderHook } from '@testing-library/react';
import type { ReactNode } from 'react';
import { RelayEnvironmentProvider } from 'react-relay';
import { Environment, Network, RecordSource, Store, type Variables } from 'relay-runtime';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';

import { useTimeshiftRates } from './useTimeshiftRates';

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

type Rates = {
  videoBps: number;
  audioBps: number;
  otherBps: number;
  psiBps: number;
  unknownBps: number;
};

// setup は、問い合わせの変数を控え、answer が返す内訳 (null なら数えられなかった) を答えるサーバーにつないだ環境を返す。
function setup(answer: (variables: Variables) => Rates | null) {
  const asked: Variables[] = [];
  const environment = new Environment({
    network: Network.create((_request, variables) => {
      asked.push(variables);

      return Promise.resolve({ data: { timeshiftStreamRates: answer(variables) } });
    }),
    store: new Store(new RecordSource()),
  });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <RelayEnvironmentProvider environment={environment}>{children}</RelayEnvironmentProvider>
  );

  return { asked, wrapper };
}

const rates = (videoBps: number): Rates => ({
  videoBps,
  audioBps: 100,
  otherBps: 10,
  psiBps: 1,
  unknownBps: 0,
});

// tick は、問い合わせの間隔を進め、応答を受け取らせる。
async function tick() {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(1_000);
  });
}

// 再生位置が進むたびに、その位置の放送時刻で問い合わせ、届いた内訳を返すことを確認する (#2665)。
test('再生している位置の放送時刻で、1 秒ごとに問い合わせる', async () => {
  const { asked, wrapper } = setup((variables) =>
    rates(variables.at === '2026-12-13T00:00:00.000Z' ? 1_000 : 2_000),
  );
  let position: number | null = Date.parse('2026-12-13T00:00:00Z');
  const { result } = renderHook(() => useTimeshiftRates('U2VydmljZTox', () => position), {
    wrapper,
  });
  await act(async () => {
    await vi.advanceTimersByTimeAsync(0);
  });
  expect(asked).toEqual([{ service: 'U2VydmljZTox', at: '2026-12-13T00:00:00.000Z' }]);
  expect(result.current).toEqual({ video: 1_000, audio: 100, other: 10, psi: 1, unknown: 0 });

  position += 1_000;
  await tick();
  expect(asked[1]).toEqual({ service: 'U2VydmljZTox', at: '2026-12-13T00:00:01.000Z' });
  expect(result.current?.video).toBe(2_000);

  // 一時停止して位置が変わらない間は、問い合わせ直さない。
  await tick();
  expect(asked).toHaveLength(2);

  // 位置が分からない間も、問い合わせない。
  position = null;
  await tick();
  expect(asked).toHaveLength(2);
});

test('数えられなかった回は、前の内訳を返し続ける', async () => {
  let counted = true;
  const { asked, wrapper } = setup(() => (counted ? rates(1_000) : null));
  let position = 0;
  const { result } = renderHook(() => useTimeshiftRates('U2VydmljZTox', () => position), {
    wrapper,
  });
  await act(async () => {
    await vi.advanceTimersByTimeAsync(0);
  });
  expect(result.current?.video).toBe(1_000);

  counted = false;
  position += 1_000;
  await tick();
  expect(asked).toHaveLength(2);
  expect(result.current?.video).toBe(1_000);

  // 数えられなかった位置で一時停止している間も、問い合わせ直さない。
  await tick();
  expect(asked).toHaveLength(2);
});

test('サービスがなくなったら、問い合わせをやめ、前の内訳を返さない', async () => {
  const { asked, wrapper } = setup(() => rates(1_000));
  let position = 0;
  const { result, rerender } = renderHook(
    ({ serviceId }: { serviceId: string | null }) => useTimeshiftRates(serviceId, () => position),
    { wrapper, initialProps: { serviceId: 'U2VydmljZTox' as string | null } },
  );
  await act(async () => {
    await vi.advanceTimersByTimeAsync(0);
  });
  expect(result.current?.video).toBe(1_000);

  rerender({ serviceId: null });
  expect(result.current).toBeNull();
  position += 1_000;
  await tick();
  expect(asked).toHaveLength(1);

  // バッファの再生に戻ったら、前の内訳を出さずに問い合わせ直す。
  const before = asked.length;
  rerender({ serviceId: 'U2VydmljZTox' });
  expect(result.current).toBeNull();
  await act(async () => {
    await vi.advanceTimersByTimeAsync(0);
  });
  expect(asked).toHaveLength(before + 1);
  expect(result.current?.video).toBe(1_000);
});
