import { notifications } from '@mantine/notifications';
import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createDemoEnvironment, renderRoute } from '../test/route';
import { Route } from './reservations_.conflicts.$reservationId';

afterEach(() => {
  cleanup();
  // 通知はテストをまたいで残るので、前のテストの「保存しました」を見つけないよう、消しておく。
  notifications.clean();
});

type Service = { id: string; channelType: { type: string } };
type Created = { id: string };
type Change = { reservation: string; priority?: number; enabled?: boolean };

// HeldTrial は、応答を待たせている試算。
type HeldTrial = { changes: Change[]; succeed: () => void };

// setup は、デモの地上波のチューナー 2 本に、同じ時間帯の時刻予約を 3 件作る。優先度は「一」「二」「三」の順に高く、「三」が競合する。
// デモのほかの予約に左右されないよう、優先度はデモの既定 (0) より高くする。
// trials.hold を true にすると、それからの試算は、succeed を呼ぶまで応答を待たせる。removed に入れた予約は一群から外す。
function setup(names: readonly string[] = ['一', '二', '三']) {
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
    const compare = root['reservationConflict'] as (args: { changes: Change[] }) => {
      entries: { reservation: { id: string } }[];
    } | null;
    const conflict = (args: { changes: Change[] }) => {
      const result = compare(args);

      return result === null
        ? null
        : {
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
          return new Promise((resolve) => {
            trials.held.push({ changes: args.changes, succeed: () => resolve(conflict(args)) });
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

// press は、見出しが title のカードの中の、番組名 name の行のボタンを押す。
const press = async (title: string, name: string, button: string) =>
  fireEvent.click(within(await rowIn(title, name)).getByRole('button', { name: button }));

const saveButton = () => screen.getByRole<HTMLButtonElement>('button', { name: '保存' });

// settle は、頼んだ描画が済むまで待つ。すぐに確認すると、前の割り当てを一度出していても見落とす。
const settle = () => act(() => new Promise((resolve) => setTimeout(resolve, 60)));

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

describe('試算の応答を待つ間の操作', () => {
  const calculating = '変更した内容で試算しています。表示中の割り当ては、変更する前の結果です。';

  // openHeld は、「三」の競合の比較を開き、それからの試算の応答を待たせる。
  async function openHeld() {
    const context = setup();
    await open(context.environment, context.ids['三']);
    await rowIn('録画できない番組', '三');
    context.trials.hold = true;

    return context;
  }

  // last は、最後に送った試算が changes のものになるまで待って返す。変更の順は問わない。
  const last = async (held: HeldTrial[], changes: Change[]) => {
    await waitFor(() => {
      expect(held.at(-1)?.changes).toHaveLength(changes.length);
      expect(held.at(-1)?.changes).toEqual(expect.arrayContaining(changes));
    });

    return held.at(-1)!;
  };

  test('試算を待つ間に別の予約も変えると、両方の変更を重ねて試算する', async () => {
    const { ids, trials } = await openHeld();

    await press('録画できない番組', '三', 'この番組を優先する');
    await press('録画する番組', '一', '無効にする');

    const trial = await last(trials.held, [
      { reservation: ids['一']!, priority: 9, enabled: false },
      { reservation: ids['二']!, priority: 8 },
      { reservation: ids['三']!, priority: 10 },
    ]);
    act(() => trial.succeed());
    await rowIn('無効にした予約', '一');
    await rowIn('録画する番組', '二');
    await rowIn('録画する番組', '三');
  });

  test('前の試算の結果を、変えた後の内容の結果として出さず、保存もさせない', async () => {
    const { ids, trials } = await openHeld();

    await press('録画する番組', '一', '無効にする');
    const older = await last(trials.held, [{ reservation: ids['一']!, enabled: false }]);
    await press('録画する番組', '二', '無効にする');
    const newer = await last(trials.held, [
      { reservation: ids['一']!, enabled: false },
      { reservation: ids['二']!, enabled: false },
    ]);

    // 前の変更の試算が後から届いても、待ち続ける。
    act(() => older.succeed());
    await settle();
    expect(screen.getByRole('status').textContent).toBe(calculating);
    expect(saveButton().disabled).toBe(true);
    await rowIn('録画できない番組', '三');

    act(() => newer.succeed());
    await rowIn('録画する番組', '三');
    expect(screen.queryByText(calculating)).toBeNull();
    expect(saveButton().disabled).toBe(false);
  });

  test('保存した後の割り当てが届くまで、保存する前の割り当てを出さず、変えさせない', async () => {
    const { ids, trials } = await openHeld();
    await press('録画する番組', '一', '無効にする');
    const trial = await last(trials.held, [{ reservation: ids['一']!, enabled: false }]);
    act(() => trial.succeed());
    await rowIn('録画する番組', '三');

    fireEvent.click(saveButton());
    const reload = await last(trials.held, []);
    await settle();
    // 保存する前の割り当てでは、「三」は録画できない。
    const third = await rowIn('録画する番組', '三');
    expect(screen.queryByRole('region', { name: '録画できない番組' })).toBeNull();
    // 押せると、保存する前の優先度を元に変えてしまう。
    expect(
      within(third).getByRole<HTMLButtonElement>('button', { name: '無効にする' }).disabled,
    ).toBe(true);
    expect(saveButton().disabled).toBe(true);

    act(() => reload.succeed());
    await screen.findByText('この予約の競合は解けています');
  });

  test('変えた予約が一群から外れたら、その予約の変更は保存しない', async () => {
    const { ids, trials, removed, updates } = await openHeld();
    await press('録画できない番組', '三', 'この番組を優先する');
    const trial = await last(trials.held, [
      { reservation: ids['一']!, priority: 9 },
      { reservation: ids['二']!, priority: 8 },
      { reservation: ids['三']!, priority: 10 },
    ]);
    removed.add(ids['一']!);
    act(() => trial.succeed());
    await waitFor(() => expect(screen.queryByRole('link', { name: '一' })).toBeNull());
    trials.hold = false;
    fireEvent.click(saveButton());

    await screen.findByText('保存しました');
    expect(updates.map((update) => update.id)).toEqual([ids['二'], ids['三']]);
  });
});
