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
function setup() {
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
    for (const [i, name] of ['一', '二', '三'].entries()) {
      ids[name] = create({
        input: {
          service: services[i]!.id,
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

// rowOf は、テーブルの、番組名 name の行を返す。
const rowOf = async (name: string) =>
  (await screen.findAllByRole('row')).find(
    (row) => within(row).queryByRole('link', { name }) !== null,
  )!;

describe('競合の比較 (#2568)', () => {
  test('優先度を変えると試算を出し、保存すると今の上書きに優先度を重ねて送る', async () => {
    const { environment, ids, conflictCalls, updates } = setup();
    await renderRoute(
      Route,
      '/reservations_/conflicts/$reservationId',
      `/reservations/conflicts/${ids['三']}`,
      environment,
    );

    const third = await rowOf('三');
    expect(within(third).getByText('競合')).toBeTruthy();

    fireEvent.change(within(third).getByRole('textbox', { name: '優先度' }), {
      target: { value: '10' },
    });

    // 試算では「三」が録れ、優先度の低い「二」が競合する。保存するまで予約は変えない。
    await waitFor(async () =>
      expect(within(await rowOf('三')).getByText('録画できる')).toBeTruthy(),
    );
    expect(within(await rowOf('二')).getAllByText('競合')).toHaveLength(1);
    expect(conflictCalls.at(-1)).toEqual([{ reservation: ids['三'], priority: 10 }]);
    expect(updates).toEqual([]);

    fireEvent.click(screen.getByRole('button', { name: '保存' }));

    await screen.findByText('保存しました。保存した後の割り当てを表示しています');
    expect(updates).toHaveLength(1);
    expect(updates[0]!.id).toBe(ids['三']);
    expect(updates[0]!.input.settings).toMatchObject({ priority: 10 });
    // 保存した後は、下書きのない試算 (今の割り当て) を読み直す。
    expect(conflictCalls.at(-1)).toEqual([]);
  });

  test('録画をやめた予約は、試算から外し、保存で無効にする', async () => {
    const { environment, ids, disabled } = setup();
    await renderRoute(
      Route,
      '/reservations_/conflicts/$reservationId',
      `/reservations/conflicts/${ids['三']}`,
      environment,
    );

    fireEvent.click(within(await rowOf('一')).getByRole('switch', { name: '録画する' }));

    await waitFor(async () =>
      expect(within(await rowOf('三')).getByText('録画できる')).toBeTruthy(),
    );
    expect(within(await rowOf('一')).getByText('無効')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: '保存' }));

    await waitFor(() => expect(disabled).toEqual([[ids['一']]]));
  });

  test('開いた予約の録画をやめて保存すると、見つからないではなく、保存したことを示す', async () => {
    const { environment, ids, disabled } = setup();
    await renderRoute(
      Route,
      '/reservations_/conflicts/$reservationId',
      `/reservations/conflicts/${ids['三']}`,
      environment,
    );

    fireEvent.click(within(await rowOf('三')).getByRole('switch', { name: '録画する' }));
    await waitFor(async () => expect(within(await rowOf('三')).getByText('無効')).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: '保存' }));

    await screen.findByText('保存しました。この予約は録画しないので、比較から外れました');
    expect(disabled).toEqual([[ids['三']]]);
    expect(screen.queryByText('この予約は見つからないか、録画の対象ではありません')).toBeNull();
  });

  test('変更を取り消すと、今の割り当てに戻る', async () => {
    const { environment, ids, conflictCalls } = setup();
    await renderRoute(
      Route,
      '/reservations_/conflicts/$reservationId',
      `/reservations/conflicts/${ids['三']}`,
      environment,
    );

    fireEvent.click(within(await rowOf('一')).getByRole('switch', { name: '録画する' }));
    await waitFor(async () => expect(within(await rowOf('一')).getByText('無効')).toBeTruthy());

    fireEvent.click(screen.getByRole('button', { name: '変更を取り消す' }));

    await waitFor(async () => expect(within(await rowOf('三')).getByText('競合')).toBeTruthy());
    expect(conflictCalls.at(-1)).toEqual([]);
  });
});
