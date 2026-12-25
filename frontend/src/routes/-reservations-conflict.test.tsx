import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createDemoEnvironment, renderRoute } from '../test/route';
import { Route } from './reservations_.conflicts.$reservationId';

afterEach(cleanup);

type Service = { id: string; channelType: { type: string } };
type Created = { id: string };
type Change = { reservation: string; priority?: number; enabled?: boolean };

// HeldTrial は、応答を待たせている試算。
type HeldTrial = { changes: Change[]; succeed: () => void; fail: () => void };

// setup は、デモの地上波のチューナー 2 本に、同じ時間帯の時刻予約を 3 件作る。優先度は「一」「二」「三」の順に高く、「三」が競合する。
// デモのほかの予約に左右されないよう、優先度はデモの既定 (0) より高くする。
// trials.hold を true にすると、それからの試算は、成功か失敗かを決めるまで応答を待たせる。removed に入れた予約は一群から外す。
function setup() {
  const conflictCalls: Change[][] = [];
  const updates: { id: string; input: { settings: Record<string, unknown> } }[] = [];
  const disabled: string[][] = [];
  const ids: Record<string, string> = {};
  const trials: { hold: boolean; held: HeldTrial[] } = { hold: false, held: [] };
  const removed = new Set<string>();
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
    const compare = root['reservationConflict'] as (args: { changes: Change[] }) => {
      entries: { reservation: { id: string } }[];
    };
    const conflict = (args: { changes: Change[] }) => {
      const result = compare(args);

      return {
        ...result,
        entries: result.entries.filter((entry) => !removed.has(entry.reservation.id)),
      };
    };
    const update = root['updateReservation'] as (args: object) => unknown;
    const setEnabled = root['setReservationsEnabled'] as (args: object) => unknown;

    return {
      reservationConflict: (args: { reservation: string; changes: Change[] }) => {
        conflictCalls.push(args.changes);
        if (trials.hold) {
          return new Promise((resolve, reject) => {
            trials.held.push({
              changes: args.changes,
              succeed: () => resolve(conflict(args)),
              fail: () => reject(new Error('trial failed')),
            });
          });
        }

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

  return { environment, ids, conflictCalls, updates, disabled, trials, removed };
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

describe('試算の応答を待つ間の操作', () => {
  const priorityOf = async (name: string) =>
    within(await rowOf(name)).getByRole<HTMLInputElement>('textbox', { name: '優先度' });
  const recordOf = async (name: string) =>
    within(await rowOf(name)).getByRole<HTMLInputElement>('switch', { name: '録画する' });
  const saveButton = () => screen.getByRole<HTMLButtonElement>('button', { name: '保存' });
  // step は、優先度の欄で矢印キーを押し、優先度を 1 つ変える。
  const step = async (name: string, key: 'ArrowUp' | 'ArrowDown') =>
    fireEvent.keyDown(await priorityOf(name), { key });
  const calculating = '変更した内容で試算しています。表示中の割り当ては、変更する前の結果です。';

  // open は、「三」の競合の比較を開き、それからの試算の応答を待たせる。
  async function open() {
    const context = setup();
    await renderRoute(
      Route,
      '/reservations_/conflicts/$reservationId',
      `/reservations/conflicts/${context.ids['三']}`,
      context.environment,
    );
    await rowOf('三');
    context.trials.hold = true;

    return context;
  }

  // last は、最後に送った試算が changes のものになるまで待って返す。
  const last = async (held: HeldTrial[], changes: Change[]) => {
    await waitFor(() => expect(held.at(-1)?.changes).toEqual(changes));

    return held.at(-1)!;
  };

  test('続けて優先度を変えると、押した回数だけ変わり、最後の優先度で試算して保存する', async () => {
    const { ids, trials, updates } = await open();

    await step('一', 'ArrowDown');
    await step('一', 'ArrowDown');
    await step('一', 'ArrowDown');
    expect((await priorityOf('一')).value).toBe('7');

    const trial = await last(trials.held, [{ reservation: ids['一']!, priority: 7 }]);
    act(() => trial.succeed());
    await waitFor(() => expect(saveButton().disabled).toBe(false));
    expect(within(await rowOf('一')).getByText('競合')).toBeTruthy();
    fireEvent.click(saveButton());

    await waitFor(() => expect(updates).toHaveLength(1));
    expect(updates[0]!.input.settings).toMatchObject({ priority: 7 });
  });

  test('録画をやめると、すぐ切り替わり、続けて戻せる', async () => {
    await open();

    fireEvent.click(await recordOf('一'));
    expect((await recordOf('一')).checked).toBe(false);
    expect((await priorityOf('一')).disabled).toBe(true);

    fireEvent.click(await recordOf('一'));
    expect((await recordOf('一')).checked).toBe(true);
    expect((await priorityOf('一')).disabled).toBe(false);
    await waitFor(() => expect(screen.queryByText(calculating)).toBeNull());
    expect(saveButton().disabled).toBe(true);
  });

  test('前の試算の結果を、変えた後の内容の結果として出さず、保存もさせない', async () => {
    const { ids, trials } = await open();

    await step('一', 'ArrowDown');
    const older = await last(trials.held, [{ reservation: ids['一']!, priority: 9 }]);
    await step('一', 'ArrowDown');
    await step('一', 'ArrowDown');
    const newer = await last(trials.held, [{ reservation: ids['一']!, priority: 7 }]);

    // 前の優先度の試算が後から届いても、待ち続ける。
    await act(async () => older.succeed());
    expect(screen.getByRole('status').textContent).toBe(calculating);
    expect(saveButton().disabled).toBe(true);
    expect(within(await rowOf('三')).getByText('競合')).toBeTruthy();

    act(() => newer.succeed());
    await waitFor(async () =>
      expect(within(await rowOf('三')).getByText('録画できる')).toBeTruthy(),
    );
    expect(screen.queryByText(calculating)).toBeNull();
    expect(saveButton().disabled).toBe(false);
  });

  test('1 件だけ元の優先度に戻すと、試算を待つ間も、保存してある優先度を元にする', async () => {
    const { ids, trials } = await open();
    trials.hold = false;
    await step('一', 'ArrowDown');
    await step('一', 'ArrowDown');
    await step('二', 'ArrowDown');
    await waitFor(() => expect(saveButton().disabled).toBe(false));
    trials.hold = true;

    await step('一', 'ArrowUp');
    await step('一', 'ArrowUp');
    expect((await priorityOf('一')).value).toBe('10');
    await last(trials.held, [{ reservation: ids['二']!, priority: 8 }]);
    // 「一」の下書きがない間に変え直しても、保存してある 10 に戻せば、「一」の変更は残らない。
    await step('一', 'ArrowDown');
    expect((await priorityOf('一')).value).toBe('9');
    await step('一', 'ArrowUp');
    const trial = await last(trials.held, [{ reservation: ids['二']!, priority: 8 }]);
    act(() => trial.succeed());

    await waitFor(() => expect(saveButton().disabled).toBe(false));
    expect((await priorityOf('一')).value).toBe('10');
  });

  test('保存した後の割り当てが届くまで、保存する前の優先度と割り当てを出さない', async () => {
    const { ids, trials } = await open();
    await step('一', 'ArrowDown');
    await step('一', 'ArrowDown');
    await step('一', 'ArrowDown');
    const trial = await last(trials.held, [{ reservation: ids['一']!, priority: 7 }]);
    act(() => trial.succeed());
    await waitFor(() => expect(saveButton().disabled).toBe(false));

    fireEvent.click(saveButton());
    const reload = await last(trials.held, []);
    // 読み直しを頼んだ後の描画が済むまで待つ。すぐに確認すると、前の割り当てを出していても見落とす。
    await act(() => new Promise((resolve) => setTimeout(resolve, 60)));
    expect(screen.queryByText('保存しました。保存した後の割り当てを表示しています')).toBeNull();
    // 押せると、保存する前の優先度に戻して見せてしまう。
    expect(screen.getByRole<HTMLButtonElement>('button', { name: '変更を取り消す' }).disabled).toBe(
      true,
    );
    expect((await priorityOf('一')).value).toBe('7');
    expect((await priorityOf('一')).disabled).toBe(true);

    act(() => reload.succeed());
    await screen.findByText('保存しました。保存した後の割り当てを表示しています');
    expect((await priorityOf('一')).value).toBe('7');
    expect((await priorityOf('一')).disabled).toBe(false);
    expect(within(await rowOf('一')).getByText('競合')).toBeTruthy();
  });

  test('試算を待つ間に変更を取り消すと、保存してある優先度に戻る', async () => {
    const { trials } = await open();

    await step('一', 'ArrowDown');
    await step('一', 'ArrowDown');
    await waitFor(() => expect(trials.held.length).toBeGreaterThan(0));
    fireEvent.click(screen.getByRole('button', { name: '変更を取り消す' }));

    await waitFor(async () => expect((await priorityOf('一')).value).toBe('10'));
    await waitFor(() => expect(screen.queryByText(calculating)).toBeNull());
    expect(within(await rowOf('三')).getByText('競合')).toBeTruthy();
    expect(saveButton().disabled).toBe(true);
  });

  test('試算に失敗したら、前の試算の結果を残さない', async () => {
    const { ids, trials } = await open();

    await step('一', 'ArrowDown');
    const trial = await last(trials.held, [{ reservation: ids['一']!, priority: 9 }]);
    act(() => trial.fail());

    await waitFor(() => expect(screen.queryByRole('row')).toBeNull());
  });

  test('変えた予約が一群から外れたら、その予約の変更は保存しない', async () => {
    const { ids, trials, removed, updates } = await open();

    await step('一', 'ArrowDown');
    await step('二', 'ArrowDown');
    const trial = await last(trials.held, [
      { reservation: ids['一']!, priority: 9 },
      { reservation: ids['二']!, priority: 8 },
    ]);
    removed.add(ids['一']!);
    act(() => trial.succeed());
    await waitFor(() => expect(screen.queryByRole('link', { name: '一' })).toBeNull());
    await waitFor(() => expect(saveButton().disabled).toBe(false));
    trials.hold = false;
    fireEvent.click(saveButton());

    await screen.findByText('保存しました。保存した後の割り当てを表示しています');
    expect(updates.map((update) => update.id)).toEqual([ids['二']]);
  });
});
