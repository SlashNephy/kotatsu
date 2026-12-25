import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { GraphQLError } from 'graphql';
import { afterEach, describe, expect, onTestFinished, test, vi } from 'vitest';

import { DataChangesProvider, useDataChangeDispatch } from '../changes/DataChanges';
import type { DemoRoot } from '../demo';
import { createDemoEnvironment, renderRoute } from '../test/route';
import { Route } from './reservations_.conflicts.$reservationId';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

type Service = { id: string; channelType: { type: string } };
type Created = { id: string };
type Change = { reservation: string; priority?: number; enabled?: boolean };

// HeldTrial は、応答を待たせている試算。
type HeldTrial = { changes: Change[]; succeed: () => void; fail: () => void };

// setup は、デモの地上波のチューナー 2 本に、同じ時間帯の時刻予約を 3 件作る。優先度は「一」「二」「三」の順に高く、「三」が競合する。
// デモのほかの予約に左右されないよう、優先度はデモの既定 (0) より高くする。
// trials.hold を true にすると、それからの試算は、成功か失敗かを決めるまで応答を待たせる。removed に入れた予約は一群から外す。
// rejecting に入れた予約は、保存に失敗する。failure.field を入れると、それからの試算は、サーバーがそのエラーで失敗する (応答の値は null になる)。
// failure.transport を入れると、それからの比較の読み込みは、サーバーに届かずに失敗する。
function setup() {
  const conflictCalls: Change[][] = [];
  const updates: { id: string; input: { settings: Record<string, unknown> } }[] = [];
  const disabled: string[][] = [];
  const ids: Record<string, string> = {};
  const trials: { hold: boolean; held: HeldTrial[] } = { hold: false, held: [] };
  const removed = new Set<string>();
  const rejecting = new Set<string>();
  const failure: { field?: Error | undefined; transport?: Error | undefined } = {};
  // remote は、ほかの端末で、番組名 name の予約の優先度を変える。
  const remote = { setPriority: (_name: string, _priority: number): void => undefined };
  const overrides = (root: DemoRoot) => {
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
    } | null;
    const conflict = (args: { changes: Change[] }) => {
      const result = compare(args);
      if (result === null) {
        return null;
      }

      return {
        ...result,
        entries: result.entries.filter((entry) => !removed.has(entry.reservation.id)),
      };
    };
    const update = root['updateReservation'] as (args: object) => unknown;
    const setEnabled = root['setReservationsEnabled'] as (args: object) => unknown;
    remote.setPriority = (name, priority) => {
      update({ id: ids[name], input: { settings: { priority } } });
    };

    return {
      reservationConflict: (args: { reservation: string; changes: Change[] }) => {
        conflictCalls.push(args.changes);
        if (failure.field !== undefined) {
          throw failure.field;
        }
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
        if (rejecting.has(args.id)) {
          throw new Error('update failed');
        }

        return update(args);
      },
      setReservationsEnabled: (args: { ids: string[]; enabled: boolean }) => {
        disabled.push(args.ids);
        if (args.ids.some((id) => rejecting.has(id))) {
          throw new Error('disable failed');
        }

        return setEnabled(args);
      },
    };
  };
  const environment = createDemoEnvironment(overrides, {
    hold: (request) => {
      if (
        failure.transport !== undefined &&
        request.name === 'reservationsConflictsReservationIdQuery'
      ) {
        throw failure.transport;
      }

      return false;
    },
  });

  return {
    environment,
    ids,
    conflictCalls,
    updates,
    disabled,
    trials,
    removed,
    rejecting,
    failure,
    remote,
  };
}

// rowOf は、テーブルの、番組名 name の行を返す。
const rowOf = async (name: string) =>
  (await screen.findAllByRole('row')).find(
    (row) => within(row).queryByRole('link', { name }) !== null,
  )!;

const priorityOf = async (name: string) =>
  within(await rowOf(name)).getByRole<HTMLInputElement>('textbox', { name: '優先度' });
const recordOf = async (name: string) =>
  within(await rowOf(name)).getByRole<HTMLInputElement>('switch', { name: '録画する' });
const saveButton = () => screen.getByRole<HTMLButtonElement>('button', { name: '保存' });
// step は、優先度の欄で矢印キーを押し、優先度を 1 つ変える。
const step = async (name: string, key: 'ArrowUp' | 'ArrowDown') =>
  fireEvent.keyDown(await priorityOf(name), { key });
const calculating = '変更した内容で試算しています。表示中の割り当ては、変更する前の結果です。';

// openPage は、「三」の競合の比較を開く。
async function openPage() {
  const context = setup();
  await renderRoute(
    Route,
    '/reservations_/conflicts/$reservationId',
    `/reservations/conflicts/${context.ids['三']}`,
    context.environment,
  );
  await rowOf('三');

  return context;
}

// openWithChanges は、「三」の競合の比較を、ほかの端末での変更の通知を受け取れるように開く。
// 返した notifyChange を呼ぶと、予約が変わったことを通知する。
async function openWithChanges() {
  const context = setup();
  const Page = Route.options.component!;
  const notify = { current: (_version: number): void => undefined };
  function Notifier() {
    const dispatch = useDataChangeDispatch();
    notify.current = (version) => dispatch({ channel: 'RESERVATIONS', version });

    return null;
  }
  Route.update({
    component: () => (
      <DataChangesProvider>
        <Notifier />
        <Page />
      </DataChangesProvider>
    ),
  });
  onTestFinished(() => {
    Route.update({ component: Page });
  });
  await renderRoute(
    Route,
    '/reservations_/conflicts/$reservationId',
    `/reservations/conflicts/${context.ids['三']}`,
    context.environment,
  );
  await rowOf('三');
  // 最初に届くバージョンは、変更として数えない。
  act(() => notify.current(1));

  return { ...context, notifyChange: () => act(() => notify.current(2)) };
}

// open は、「三」の競合の比較を開き、それからの試算の応答を待たせる。
async function open() {
  const context = await openPage();
  context.trials.hold = true;

  return context;
}

// last は、最後に送った試算が changes のものになるまで待って返す。
const last = async (held: HeldTrial[], changes: Change[]) => {
  await waitFor(() => expect(held.at(-1)?.changes).toEqual(changes));

  return held.at(-1)!;
};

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

const saveFailed = '保存できませんでした。もう一度試してください';
const discardButton = () =>
  screen.getByRole<HTMLButtonElement>('button', { name: '変更を取り消す' });

describe('変更の一部だけを保存できた後', () => {
  // sent は、保存で送った優先度を、「一7」のように、番組名と優先度で返す。
  const sent = ({ ids, updates }: ReturnType<typeof setup>) =>
    updates.map(({ id, input }) => {
      const name = Object.keys(ids).find((key) => ids[key] === id);

      return `${name}${String(input.settings['priority'])}`;
    });

  // savePartly は、「二」を 9 から 8 に、「一」を 10 から 7 に変えて保存し、「一」だけを保存できた状態にする。
  async function savePartly(context: ReturnType<typeof setup>) {
    await step('二', 'ArrowDown');
    // 「二」だけを変えた試算を読んでおく。
    await waitFor(() => expect(saveButton().disabled).toBe(false));
    await step('一', 'ArrowDown');
    await step('一', 'ArrowDown');
    await step('一', 'ArrowDown');
    await waitFor(() => expect(saveButton().disabled).toBe(false));
    context.rejecting.add(context.ids['二']!);
    fireEvent.click(saveButton());
    await screen.findByText(saveFailed);
    await waitFor(() => expect(saveButton().disabled).toBe(false));
    expect(sent(context)).toEqual(['一7', '二8']);

    return context;
  }

  test('保存できた予約を保存する前の優先度に戻すと、戻す変更が残り、保存できる', async () => {
    const context = await savePartly(await openPage());
    context.rejecting.clear();

    await step('一', 'ArrowUp');
    await step('一', 'ArrowUp');
    await step('一', 'ArrowUp');
    await waitFor(() => expect(saveButton().disabled).toBe(false));
    expect((await priorityOf('一')).value).toBe('10');
    fireEvent.click(saveButton());

    await screen.findByText('保存しました。保存した後の割り当てを表示しています');
    expect(sent(context).slice(2)).toEqual(['一10', '二8']);
  });

  test('録画をやめる変更だけを保存できなかったときも、保存できた優先度を元に戻せる', async () => {
    const context = await openPage();
    await step('一', 'ArrowDown');
    fireEvent.click(await recordOf('二'));
    await waitFor(() => expect(saveButton().disabled).toBe(false));
    context.rejecting.add(context.ids['二']!);
    fireEvent.click(saveButton());
    await screen.findByText(saveFailed);
    // 読み直しが終わるまでは、入力を受け付けない。
    await waitFor(() => expect(saveButton().disabled).toBe(false));

    await step('一', 'ArrowUp');
    await waitFor(() => expect(saveButton().disabled).toBe(false));

    expect((await priorityOf('一')).value).toBe('10');
    expect((await recordOf('二')).checked).toBe(false);
  });

  test('保存できなかった予約を元に戻すと、保存できた優先度は残り、保存する変更はなくなる', async () => {
    await savePartly(await openPage());

    await step('二', 'ArrowUp');

    await waitFor(() => expect(screen.queryByText(calculating)).toBeNull());
    expect((await priorityOf('一')).value).toBe('7');
    expect((await priorityOf('二')).value).toBe('9');
    expect(saveButton().disabled).toBe(true);
    expect(screen.queryByText(saveFailed)).toBeNull();
  });

  test('もう一度保存すると、保存できなかった変更だけを送る', async () => {
    const context = await savePartly(await openPage());
    context.rejecting.clear();

    fireEvent.click(saveButton());

    await screen.findByText('保存しました。保存した後の割り当てを表示しています');
    expect(sent(context).slice(2)).toEqual(['二8']);
  });

  test('変更を取り消すと、保存できた優先度に戻り、保存する前の割り当てを出さない', async () => {
    const { trials } = await savePartly(await openPage());
    trials.hold = true;

    fireEvent.click(discardButton());
    const trial = await last(trials.held, []);
    expect((await priorityOf('一')).value).toBe('7');
    expect((await priorityOf('二')).value).toBe('9');
    expect(screen.getByRole('status').textContent).toBe(calculating);

    act(() => trial.succeed());
    await waitFor(() => expect(screen.queryByText(calculating)).toBeNull());
    expect((await priorityOf('一')).value).toBe('7');
    expect(within(await rowOf('一')).getByText('競合')).toBeTruthy();
  });

  test('保存できた予約の優先度がほかの端末で変わったら、その値を出し、試算にも使う', async () => {
    const page = await openWithChanges();
    await savePartly(page);
    page.remote.setPriority('一', 5);
    page.notifyChange();

    await waitFor(async () => expect((await priorityOf('一')).value).toBe('5'), { timeout: 4000 });
    expect((await priorityOf('二')).value).toBe('8');
    expect(page.conflictCalls.at(-1)).toEqual([{ reservation: page.ids['二'], priority: 8 }]);

    // 残りの変更を元に戻すと、何も重ねていない、いまの割り当てになる。
    await step('二', 'ArrowUp');
    await waitFor(() => expect(page.conflictCalls.at(-1)).toEqual([]));
    await waitFor(() => expect(screen.queryByText(calculating)).toBeNull());
    expect((await priorityOf('一')).value).toBe('5');
  });
});

describe('変更の一部だけを保存した後の読み直し', () => {
  // prepare は、「二」を 9 から 8 に、「一」を 10 から 7 に変え、「二」の保存だけが失敗するようにする。
  // 「二」だけを変えた試算も、「一」が 10 のときに、画面に出さないまま読んである。
  async function prepare() {
    const context = await openPage();
    await step('二', 'ArrowDown');
    await step('一', 'ArrowDown');
    await step('一', 'ArrowDown');
    await step('一', 'ArrowDown');
    await waitFor(() => expect(saveButton().disabled).toBe(false));
    context.rejecting.add(context.ids['二']!);

    return context;
  }

  test('残った変更だけで試算し直し、届くまで、保存できた優先度を出したまま変えさせない', async () => {
    const { ids, trials } = await prepare();
    trials.hold = true;
    fireEvent.click(saveButton());

    await screen.findByText(saveFailed);
    const trial = await last(trials.held, [{ reservation: ids['二']!, priority: 8 }]);
    // 読み直しを頼んだ後の描画が済むまで待つ。すぐに確認すると、保存する前の値を出していても見落とす。
    await act(() => new Promise((resolve) => setTimeout(resolve, 60)));
    expect(saveButton().disabled).toBe(true);
    expect((await priorityOf('一')).value).toBe('7');
    expect((await priorityOf('一')).disabled).toBe(true);

    act(() => trial.succeed());
    await waitFor(() => expect(saveButton().disabled).toBe(false));
    expect((await priorityOf('一')).value).toBe('7');
    // 保存した「一」は、いまの割り当てでも競合している。
    expect(within(await rowOf('一')).queryByText('録画できる')).toBeNull();
    expect(screen.getByText(saveFailed)).toBeTruthy();
  });

  test('保存できなかった予約を元に戻しても、保存する前に読んだ割り当てを出さない', async () => {
    const { conflictCalls } = await prepare();
    fireEvent.click(saveButton());
    await screen.findByText(saveFailed);
    await waitFor(async () => expect((await priorityOf('二')).disabled).toBe(false));

    await step('二', 'ArrowUp');

    await waitFor(() => expect(conflictCalls.at(-1)).toEqual([]));
    await waitFor(() => expect(screen.queryByText(calculating)).toBeNull());
    expect(within(await rowOf('一')).queryByText('録画できる')).toBeNull();
    expect(within(await rowOf('三')).queryByText('競合')).toBeNull();
  });
});

describe('保存できなかったことの表示', () => {
  // failToSave は、「二」を変えて、保存に失敗した状態にする。
  async function failToSave() {
    const context = await openPage();
    await step('二', 'ArrowDown');
    await waitFor(() => expect(saveButton().disabled).toBe(false));
    context.rejecting.add(context.ids['二']!);
    fireEvent.click(saveButton());
    await screen.findByText(saveFailed);
  }

  test.each([
    { name: '変更を取り消す', clear: async () => fireEvent.click(discardButton()) },
    { name: '変更を元に戻す', clear: () => step('二', 'ArrowUp') },
  ])('なくなった変更の失敗を、別の変更をしたときにまた出さない ($name)', async ({ clear }) => {
    await failToSave();

    await clear();
    await waitFor(() => expect(saveButton().disabled).toBe(true));
    await step('一', 'ArrowDown');
    await waitFor(() => expect(saveButton().disabled).toBe(false));

    expect(screen.queryByText(saveFailed)).toBeNull();
  });

  test('保存できなかった変更が残っている間は、別の変更をしても出したままにする', async () => {
    await failToSave();

    await step('一', 'ArrowDown');
    await waitFor(() => expect(saveButton().disabled).toBe(false));

    expect(screen.getByText(saveFailed)).toBeTruthy();
  });
});

describe('比較の読み込みの失敗', () => {
  const notFound = 'この予約は見つからないか、録画の対象ではありません';
  const trialError =
    '変更した内容を試算できませんでした。保存していない変更は残っています。時間をおいてやり直してください';
  const reloadError =
    '保存しましたが、保存した後の割り当てを読み込めませんでした。時間をおいてやり直してください';
  const retry = () => fireEvent.click(screen.getByRole('button', { name: '再試行' }));
  // fail は、それからの比較の読み込みを失敗させる。
  const fail = ({ failure }: ReturnType<typeof setup>, kind: 'field' | 'transport') => {
    // React は、ErrorBoundary が捕まえたエラーも出力する。
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    failure[kind] = new Error('comparison failed');
  };
  const recover = ({ failure }: ReturnType<typeof setup>) => {
    failure.field = undefined;
    failure.transport = undefined;
  };
  const kinds = [
    { kind: 'field', name: 'サーバーの中で失敗' },
    { kind: 'transport', name: 'サーバーに届かない' },
  ] as const;

  test.each(kinds)(
    '試算に失敗したことを示し、再試行すると、残した変更で試算する ($name)',
    async ({ kind }) => {
      const context = await openPage();
      fail(context, kind);
      await step('一', 'ArrowDown');

      await screen.findByText(trialError);
      expect(screen.queryByText(notFound)).toBeNull();

      recover(context);
      retry();
      expect((await priorityOf('一')).value).toBe('9');
      await waitFor(() => expect(saveButton().disabled).toBe(false));
      expect(context.conflictCalls.at(-1)).toEqual([
        { reservation: context.ids['一'], priority: 9 },
      ]);
    },
  );

  test.each(kinds)(
    '保存した後の読み直しに失敗したら、保存できたことと、読み込めなかったことを示す ($name)',
    async ({ kind }) => {
      const context = await openPage();
      await step('一', 'ArrowDown');
      await waitFor(() => expect(saveButton().disabled).toBe(false));
      fail(context, kind);
      fireEvent.click(saveButton());

      await screen.findByText(reloadError);
      expect(
        screen.queryByText('保存しました。この予約は録画しないので、比較から外れました'),
      ).toBeNull();

      recover(context);
      retry();
      await screen.findByText('保存しました。保存した後の割り当てを表示しています');
      expect((await priorityOf('一')).value).toBe('9');
    },
  );

  test.each(kinds)(
    '一部だけ保存した後の試算にも失敗したら、再試行した後も、残った変更と、保存できなかったことを示す ($name)',
    async ({ kind }) => {
      const context = await openPage();
      await step('二', 'ArrowDown');
      await step('一', 'ArrowDown');
      await waitFor(() => expect(saveButton().disabled).toBe(false));
      context.rejecting.add(context.ids['二']!);
      fail(context, kind);
      fireEvent.click(saveButton());
      await screen.findByText(trialError);

      recover(context);
      retry();
      expect((await priorityOf('二')).value).toBe('8');
      expect(screen.getByText(saveFailed)).toBeTruthy();

      context.rejecting.clear();
      await waitFor(() => expect(saveButton().disabled).toBe(false));
      fireEvent.click(saveButton());
      await screen.findByText('保存しました。保存した後の割り当てを表示しています');
      expect(screen.queryByText(saveFailed)).toBeNull();
    },
  );

  test('保存した後の割り当てを読み込めていれば、後の読み直しの失敗を、保存した後の失敗とは示さない', async () => {
    const page = await openWithChanges();
    await step('一', 'ArrowDown');
    await waitFor(() => expect(saveButton().disabled).toBe(false));
    fireEvent.click(saveButton());
    await screen.findByText('保存しました。保存した後の割り当てを表示しています');

    fail(page, 'field');
    page.notifyChange();

    await screen.findByText('読み込めませんでした。時間をおいてやり直してください', undefined, {
      timeout: 4000,
    });
    expect(screen.queryByText(reloadError)).toBeNull();
  });

  test('開いた予約を無効にした後の読み直しに失敗しても、再試行すると、比較から外れたことを示す', async () => {
    const context = await openPage();
    fireEvent.click(await recordOf('三'));
    await waitFor(() => expect(saveButton().disabled).toBe(false));
    fail(context, 'field');
    fireEvent.click(saveButton());
    await screen.findByText(reloadError);

    recover(context);
    retry();

    await screen.findByText('保存しました。この予約は録画しないので、比較から外れました');
  });

  test.each(kinds)(
    '開いたときの読み込みに失敗したら、見つからないとは示さない ($name)',
    async ({ kind }) => {
      const context = setup();
      fail(context, kind);
      await renderRoute(
        Route,
        '/reservations_/conflicts/$reservationId',
        `/reservations/conflicts/${context.ids['三']}`,
        context.environment,
      );

      await screen.findByText('読み込めませんでした。時間をおいてやり直してください');
      expect(screen.queryByText(notFound)).toBeNull();

      recover(context);
      retry();
      expect(await rowOf('三')).toBeTruthy();
    },
  );

  test('予約の ID が正しくなければ、見つからないことを示す', async () => {
    const context = setup();
    fail(context, 'field');
    context.failure.field = new GraphQLError('invalid reservation ID', {
      extensions: { code: 'BAD_USER_INPUT' },
    });
    await renderRoute(
      Route,
      '/reservations_/conflicts/$reservationId',
      '/reservations/conflicts/unknown',
      context.environment,
    );

    await screen.findByText(notFound);
    expect(screen.queryByRole('button', { name: '再試行' })).toBeNull();
  });
});

test('ほかの端末で予約が変わって読み直す間も、比較と変更を出したままにする', async () => {
  const { trials, notifyChange } = await openWithChanges();
  await step('一', 'ArrowDown');
  await waitFor(() => expect(saveButton().disabled).toBe(false));
  const input = await priorityOf('一');
  trials.hold = true;

  notifyChange();
  await waitFor(() => expect(trials.held).toHaveLength(1), { timeout: 4000 });
  await act(() => new Promise((resolve) => setTimeout(resolve, 60)));

  // 読み込み中の表示に替えると、React は、入力していた欄を隠す。
  expect(input.closest('[style*="display: none"]')).toBeNull();
  expect(await priorityOf('一')).toBe(input);
  expect(input.value).toBe('9');
});
