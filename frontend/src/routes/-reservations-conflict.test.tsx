import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createDemoEnvironment, renderRoute } from '../test/route';
import { Route } from './reservations_.conflicts.$reservationId';

afterEach(cleanup);

type Service = { id: string; channelType: { type: string } };
type Created = { id: string };
type Change = { reservation: string; priority?: number; enabled?: boolean };

// setup は、デモの地上波のチューナー 2 本に、同じ時間帯の時刻予約を 3 件作る。優先度は「一」「二」「三」の順に高く、「三」が競合する。
// デモのほかの予約に左右されないよう、優先度はデモの既定 (0) より高くする。
function setup(names: readonly string[] = ['一', '二', '三']) {
  const conflictCalls: Change[][] = [];
  const updates: { id: string; input: { settings: Record<string, unknown> } }[] = [];
  const disabled: string[][] = [];
  const ids: Record<string, string> = {};
  const environment = createDemoEnvironment((root) => {
    const services = (root['services'] as () => Service[])().filter(
      (service) => service.channelType.type === 'GR',
    );
    const create = root['createTimeReservation'] as (args: { input: object }) => Created;
    const start = new Date(Date.now() + 2 * 86_400_000);
    start.setUTCHours(18, 0, 0, 0);
    const end = new Date(start.getTime() + 3_600_000);
    for (const [i, name] of names.entries()) {
      ids[name] = create({
        input: {
          service: services[i % services.length]!.id,
          startAt: start.toISOString(),
          endAt: end.toISOString(),
          name,
          settings: { priority: 10 - i },
        },
      }).id;
    }
    const conflict = root['reservationConflict'] as (args: { changes: Change[] }) => unknown;
    const update = root['updateReservation'] as (args: object) => unknown;
    const setEnabled = root['setReservationsEnabled'] as (args: object) => unknown;

    return {
      reservationConflict: (args: { reservation: string; changes: Change[] }) => {
        conflictCalls.push(args.changes);

        return conflict(args);
      },
      updateReservation: (args: { id: string; input: { settings: Record<string, unknown> } }) => {
        updates.push(args);

        return update(args);
      },
      setReservationsEnabled: (args: { ids: string[]; enabled: boolean }) => {
        disabled.push(args.ids);

        return setEnabled(args);
      },
    };
  });

  return { environment, ids, conflictCalls, updates, disabled };
}

const open = (environment: ReturnType<typeof setup>['environment'], id: string | undefined) =>
  renderRoute(
    Route,
    '/reservations_/conflicts/$reservationId',
    `/reservations/conflicts/${id}`,
    environment,
  );

// rowIn は、見出しが title のカードの中の、番組名 name の行を返す。
const rowIn = async (title: string, name: string) => {
  const section = await screen.findByRole('region', { name: title });

  return (await within(section).findByRole('link', { name })).closest('li')!;
};

describe('競合の比較 (#2568)', () => {
  test('録画できない番組を優先すると試算を出し、保存すると今の上書きに優先度を重ねて送る', async () => {
    const { environment, ids, conflictCalls, updates } = setup();
    await open(environment, ids['三']);

    const third = await rowIn('録画できない番組', '三');
    expect(screen.getByRole('alert').textContent).toContain(
      '3番組が重なり、使えるチューナーは2本です',
    );
    fireEvent.click(within(third).getByRole('button', { name: 'この番組を優先する' }));

    // 試算では「三」が録れ、優先度の低い「二」が競合する。上限の「一」は、順を保ったまま下げる。保存するまで予約は変えない。
    await rowIn('録画する番組', '三');
    await rowIn('録画できない番組', '二');
    expect(conflictCalls.at(-1)).toHaveLength(3);
    expect(conflictCalls.at(-1)).toEqual(
      expect.arrayContaining([
        { reservation: ids['一'], priority: 9 },
        { reservation: ids['二'], priority: 8 },
        { reservation: ids['三'], priority: 10 },
      ]),
    );
    expect(updates).toEqual([]);
    // 押したボタンはなくなるので、移った先の番組名にフォーカスを移す。
    expect(document.activeElement?.textContent).toBe('三');

    fireEvent.click(screen.getByRole('button', { name: '保存' }));

    await screen.findByText('保存しました');
    expect(
      Object.fromEntries(updates.map(({ id, input }) => [id, input.settings['priority']])),
    ).toEqual({ [ids['一']!]: 9, [ids['二']!]: 8, [ids['三']!]: 10 });
    // 保存した後は、下書きのない試算 (今の割り当て) を読み直す。
    expect(conflictCalls.at(-1)).toEqual([]);
  });

  test('無効にした予約は、試算から外し、保存する前なら有効に戻せる', async () => {
    const { environment, ids, disabled } = setup();
    await open(environment, ids['三']);

    fireEvent.click(
      within(await rowIn('録画する番組', '一')).getByRole('button', { name: '無効にする' }),
    );
    await rowIn('録画する番組', '三');
    expect(screen.getByRole('alert').textContent).toBe('競合が解ける見込みです');

    fireEvent.click(
      within(await rowIn('無効にした予約', '一')).getByRole('button', { name: '有効にする' }),
    );
    await rowIn('録画できない番組', '三');
    expect(screen.getByRole<HTMLButtonElement>('button', { name: '保存' }).disabled).toBe(true);

    fireEvent.click(
      within(await rowIn('録画する番組', '一')).getByRole('button', { name: '無効にする' }),
    );
    await rowIn('無効にした予約', '一');
    fireEvent.click(screen.getByRole('button', { name: '保存' }));

    await waitFor(() => expect(disabled).toEqual([[ids['一']]]));
  });

  test('開いた予約を無効にして保存すると、見つからないではなく、保存したことを示す', async () => {
    const { environment, ids, disabled } = setup();
    await open(environment, ids['三']);

    fireEvent.click(
      within(await rowIn('録画できない番組', '三')).getByRole('button', { name: /三/ }),
    );
    fireEvent.click(await screen.findByRole('menuitem', { name: '無効にする' }));
    await rowIn('無効にした予約', '三');
    fireEvent.click(screen.getByRole('button', { name: '保存' }));

    await screen.findByText('この予約は録画しないので、比較から外れました');
    expect(disabled).toEqual([[ids['三']]]);
    expect(screen.queryByText('この予約は見つからないか、録画の対象ではありません')).toBeNull();
  });

  test('録画できない番組が多いときは、番組名の代わりに件数を出す', async () => {
    const { environment, ids } = setup(['一', '二', '三', '四', '五', '六']);
    await open(environment, ids['六']);

    await rowIn('録画できない番組', '六');
    const alert = screen.getByRole('alert');
    expect(alert.textContent).toContain('チューナーが足りず、4番組が録画できない見込みです');
    expect(alert.textContent).toContain('6番組が重なり、使えるチューナーは2本です');
    expect(alert.textContent).not.toContain('「六」');
  });
});
