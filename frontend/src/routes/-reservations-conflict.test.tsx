import { notifications } from '@mantine/notifications';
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
// rejecting に入れた予約は、保存に失敗する。failure.field を入れると、それからの試算は、サーバーがそのエラーで失敗する (応答の値は null になる)。
// saves.hold を true にすると、それからの優先度の保存は、held の関数を呼ぶまで応答を待たせる。
// failure.transport を入れると、それからの比較の読み込みは、サーバーに届かずに失敗する。
function setup(names: readonly string[] = ['一', '二', '三']) {
  const conflictCalls: Change[][] = [];
  const updates: { id: string; input: { settings: Record<string, unknown> } }[] = [];
  const disabled: string[][] = [];
  const ids: Record<string, string> = {};
  const trials: { hold: boolean; held: HeldTrial[] } = { hold: false, held: [] };
  const removed = new Set<string>();
  const rejecting = new Set<string>();
  const saves: { hold: boolean; held: (() => void)[] } = { hold: false, held: [] };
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
          return new Promise((resolve) => {
            trials.held.push({ changes: args.changes, succeed: () => resolve(conflict(args)) });
          });
        }

        return conflict(args);
      },
      updateReservation: (args: { id: string; input: { settings: Record<string, unknown> } }) => {
        updates.push(args);
        if (rejecting.has(args.id)) {
          throw new Error('update failed');
        }
        if (saves.hold) {
          return new Promise((resolve) => {
            saves.held.push(() => resolve(update(args)));
          });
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
    saves,
    failure,
    remote,
  };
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

// last は、最後に送った試算が changes のものになるまで待って返す。変更の順は問わない。
const last = async (held: HeldTrial[], changes: Change[]) => {
  await waitFor(() => {
    expect(held.at(-1)?.changes).toHaveLength(changes.length);
    expect(held.at(-1)?.changes).toEqual(expect.arrayContaining(changes));
  });

  return held.at(-1)!;
};

// settle は、頼んだ描画が済むまで待つ。すぐに確認すると、前の割り当てを一度出していても見落とす。
const settle = () => act(() => new Promise((resolve) => setTimeout(resolve, 60)));

const dropped = '比較から外れた予約の変更は保存していません。予約の一覧で確認してください。';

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
    // 保存した後は、下書きのない試算 (今の割り当て) を読み直す。読み直しは「保存しました」を出した後に始まるので、待つ。
    await waitFor(() => expect(conflictCalls.at(-1)).toEqual([]));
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
    const { ids, trials, removed, updates, conflictCalls } = await openHeld();
    await press('録画できない番組', '三', 'この番組を優先する');
    const trial = await last(trials.held, [
      { reservation: ids['一']!, priority: 9 },
      { reservation: ids['二']!, priority: 8 },
      { reservation: ids['三']!, priority: 10 },
    ]);
    removed.add(ids['一']!);
    trials.hold = false;
    act(() => trial.succeed());
    await waitFor(() => expect(screen.queryByRole('link', { name: '一' })).toBeNull());

    // 保存しない変更は、試算にも重ねない。
    await waitFor(() =>
      expect(new Set(conflictCalls.at(-1)?.map((change) => change.reservation))).toEqual(
        new Set([ids['二'], ids['三']]),
      ),
    );
    await screen.findByText(dropped);
    await waitFor(() => expect(saveButton().disabled).toBe(false));
    fireEvent.click(saveButton());

    await screen.findByText('保存しました');
    expect(updates.map((update) => update.id)).toEqual([ids['二'], ids['三']]);
  });
});

const saveFailed = '保存できませんでした。時間をおいてやり直してください。';

// openPage は、names の最後の予約の競合の比較を開く。
async function openPage(names?: readonly string[]) {
  const context = setup(names);
  const name = names?.at(-1) ?? '三';
  await open(context.environment, context.ids[name]);
  await rowIn('録画できない番組', name);

  return context;
}

// openWithChanges は、「三」の競合の比較を、ほかの端末での変更の通知を受け取れるように開く。
// 返した notifyChange を呼ぶと、予約が変わったことを通知する。
async function openWithChanges() {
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
  const context = await openPage();
  // 最初に届くバージョンは、変更として数えない。
  act(() => notify.current(1));

  return { ...context, notifyChange: () => act(() => notify.current(2)) };
}

// sent は、保存で送った優先度を、「一9」のように、番組名と優先度で返す。
const sent = ({ ids, updates }: Pick<ReturnType<typeof setup>, 'ids' | 'updates'>) =>
  updates.map(({ id, input }) => {
    const name = Object.keys(ids).find((key) => ids[key] === id);

    return `${name}${String(input.settings['priority'])}`;
  });

const savable = () => waitFor(() => expect(saveButton().disabled).toBe(false));

describe('変更の一部だけを保存できた後', () => {
  // savePartly は、「三」を優先し (一 10→9、二 9→8、三 8→10)、「一」だけを保存できた状態にする。
  async function savePartly(context: Awaited<ReturnType<typeof openPage>>) {
    await press('録画できない番組', '三', 'この番組を優先する');
    await rowIn('録画できない番組', '二');
    context.rejecting.add(context.ids['二']!);
    fireEvent.click(saveButton());
    await screen.findByText(saveFailed);
    await savable();
    expect(sent(context)).toEqual(['一9', '二8']);
    context.rejecting.clear();

    return context;
  }

  test('もう一度保存すると、保存できなかった変更だけを送る', async () => {
    const context = await savePartly(await openPage());

    fireEvent.click(saveButton());

    await waitFor(() => expect(sent(context).slice(2)).toEqual(['二8', '三10']));
    await waitFor(() => expect(context.conflictCalls.at(-1)).toEqual([]));
    expect(screen.queryByText(saveFailed)).toBeNull();
  });

  test('保存できた予約を、保存する前の優先度に戻す変更も、保存できる', async () => {
    const context = await savePartly(await openPage());

    // 「二」、「一」の順に優先すると、どの予約も、初めに保存してあった優先度 (一 10、二 9、三 8) に戻る。
    await press('録画できない番組', '二', 'この番組を優先する');
    await press('録画できない番組', '一', 'この番組を優先する');
    await rowIn('録画できない番組', '三');
    await savable();
    fireEvent.click(saveButton());

    await waitFor(() => expect(sent(context).slice(2)).toEqual(['一10']));
  });

  test('保存できた予約がほかの端末で変わったら、その優先度で試算する', async () => {
    const context = await openWithChanges();
    await savePartly(context);

    context.remote.setPriority('一', 5);
    context.notifyChange();

    const section = await screen.findByRole('region', { name: '録画できない番組' });
    await within(section).findByRole('link', { name: '一' }, { timeout: 4000 });
    await rowIn('録画する番組', '二');
  });

  test('残った変更だけで試算し直し、届くまで、保存する前に読んだ割り当てを出さず、変えさせない', async () => {
    const { ids, trials, rejecting, conflictCalls } = await openPage(['一', '二', '三', '四']);
    // 「四」だけを無効にした試算を、ほかの優先度を保存する前に読んでおく。このときは「三」が録画できない。
    await press('録画できない番組', '四', '四の操作');
    fireEvent.click(await screen.findByRole('menuitem', { name: '無効にする' }));
    await rowIn('無効にした予約', '四');
    await press('録画できない番組', '三', 'この番組を優先する');
    await rowIn('録画できない番組', '二');
    rejecting.add(ids['四']!);
    trials.hold = true;
    fireEvent.click(saveButton());

    await screen.findByText(saveFailed);
    const trial = await last(trials.held, [{ reservation: ids['四']!, enabled: false }]);
    await settle();
    await rowIn('録画できない番組', '二');
    const third = await rowIn('録画する番組', '三');
    expect(
      within(third).getByRole<HTMLButtonElement>('button', { name: '無効にする' }).disabled,
    ).toBe(true);
    expect(saveButton().disabled).toBe(true);

    trials.hold = false;
    act(() => trial.succeed());
    await savable();
    await rowIn('録画できない番組', '二');
    expect(screen.getByText(saveFailed)).toBeTruthy();

    // 残った変更を元に戻しても、開いたときに読んだ割り当て (「三」が録画できない) は出さない。
    await press('無効にした予約', '四', '有効にする');
    await rowIn('録画できない番組', '四');
    expect(conflictCalls.at(-1)).toEqual([]);
    await rowIn('録画できない番組', '二');
    await rowIn('録画する番組', '三');
  });
});

describe('一部だけ保存した後に、保存できなかった予約が一群から外れたとき', () => {
  // saveThenDrop は、「三」を優先して「一」を無効にし、優先度だけを保存できて、names の予約が一群から外れた状態にする。
  async function saveThenDrop(names: readonly string[]) {
    const context = await openPage();
    await press('録画できない番組', '三', 'この番組を優先する');
    await rowIn('録画する番組', '三');
    await press('録画する番組', '一', '無効にする');
    await rowIn('無効にした予約', '一');
    context.rejecting.add(context.ids['一']!);
    for (const name of names) {
      context.removed.add(context.ids[name]!);
    }
    fireEvent.click(saveButton());
    await waitFor(() => expect(context.disabled).toEqual([[context.ids['一']]]));

    return context;
  }

  test('競合が解けても、保存していない変更があったことを示す', async () => {
    await saveThenDrop(['一', '二', '三']);

    await screen.findByText('この予約の競合は解けています');
    await screen.findByText(dropped);
  });

  test('外れた予約の変更だけが残っていたら、保存できたことにせず、保存していないことを示す', async () => {
    const { conflictCalls } = await saveThenDrop(['一']);

    await screen.findByText(dropped);
    await waitFor(() => expect(conflictCalls.at(-1)).toEqual([]));
    await settle();
    expect(saveButton().disabled).toBe(true);
    expect(screen.queryByText('保存しました')).toBeNull();

    // 次の変更をしたら、前の変更のことは示さない。
    await press('録画できない番組', '二', 'この番組を優先する');
    await waitFor(() => expect(screen.queryByText(dropped)).toBeNull());
  });
});

describe('保存できなかったことの表示', () => {
  // failToSave は、「一」を無効にして、保存に失敗した状態にする。
  async function failToSave() {
    const context = await openPage();
    await press('録画する番組', '一', '無効にする');
    await rowIn('無効にした予約', '一');
    context.rejecting.add(context.ids['一']!);
    fireEvent.click(saveButton());
    await screen.findByText(saveFailed);
  }

  test('なくなった変更の失敗を、別の変更をしたときにまた出さない', async () => {
    await failToSave();

    await press('無効にした予約', '一', '有効にする');
    await rowIn('録画できない番組', '三');
    expect(screen.queryByText(saveFailed)).toBeNull();
    await press('録画する番組', '二', '無効にする');
    await rowIn('無効にした予約', '二');

    expect(screen.queryByText(saveFailed)).toBeNull();
  });

  test('保存できなかった変更が残っている間は、別の変更をしても出したままにする', async () => {
    await failToSave();

    await press('録画する番組', '二', '無効にする');
    await rowIn('無効にした予約', '二');

    expect(screen.getByText(saveFailed)).toBeTruthy();
  });
});

describe('比較の読み込みの失敗', () => {
  const notFound = 'この予約は見つからないか、録画の対象ではありません';
  const loadError = '読み込めませんでした。時間をおいてやり直してください。';
  const trialError =
    '変更した内容を試算できませんでした。保存していない変更は残っています。時間をおいてやり直してください。';
  const reloadError =
    '保存しましたが、保存した後の割り当てを読み込めませんでした。時間をおいてやり直してください。';
  const disabledAfterSave = 'この予約は録画しないので、比較から外れました';
  const retry = () => fireEvent.click(screen.getByRole('button', { name: '再試行' }));
  type Failure = ReturnType<typeof setup>['failure'];
  // fail は、それからの比較の読み込みを失敗させる。
  const fail = (failure: Failure, kind: 'field' | 'transport') => {
    // React は、ErrorBoundary が捕まえたエラーも出力する。
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    failure[kind] = new Error('comparison failed');
  };
  const recover = (failure: Failure) => {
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
      const { ids, failure, conflictCalls } = await openPage();
      fail(failure, kind);
      await press('録画する番組', '一', '無効にする');

      await screen.findByText(trialError);
      expect(screen.queryByText(notFound)).toBeNull();

      recover(failure);
      retry();
      await rowIn('無効にした予約', '一');
      await savable();
      expect(conflictCalls.at(-1)).toEqual([{ reservation: ids['一'], enabled: false }]);
    },
  );

  test.each(kinds)(
    '保存した後の読み直しに失敗したら、保存できたことと、読み込めなかったことを示す ($name)',
    async ({ kind }) => {
      const { environment, failure } = await openPage();
      const compared = vi.spyOn(environment.getNetwork(), 'execute');
      await press('録画できない番組', '三', 'この番組を優先する');
      await rowIn('録画できない番組', '二');
      fail(failure, kind);
      compared.mockClear();
      fireEvent.click(saveButton());

      await screen.findByText(reloadError);
      // 2 回送ると、再試行が、送信中のもう 1 回の失敗を受け取る (#3440)。
      const reloads = compared.mock.calls.filter(
        ([request]) => request.name === 'reservationsConflictsReservationIdQuery',
      );
      expect(reloads).toHaveLength(1);
      expect(screen.queryByText(disabledAfterSave)).toBeNull();

      recover(failure);
      retry();
      await rowIn('録画できない番組', '二');
      await rowIn('録画する番組', '三');
      expect(saveButton().disabled).toBe(true);
    },
  );

  test.each(kinds)(
    '一部だけ保存した後の試算にも失敗したら、再試行した後も、残った変更と、保存できなかったことを示す ($name)',
    async ({ kind }) => {
      const context = await openPage();
      await press('録画できない番組', '三', 'この番組を優先する');
      await rowIn('録画できない番組', '二');
      context.rejecting.add(context.ids['二']!);
      fail(context.failure, kind);
      fireEvent.click(saveButton());
      await screen.findByText(trialError);

      recover(context.failure);
      context.rejecting.clear();
      retry();
      await rowIn('録画できない番組', '二');
      expect(screen.getByText(saveFailed)).toBeTruthy();

      await savable();
      fireEvent.click(saveButton());
      await waitFor(() => expect(sent(context)).toEqual(['一9', '二8', '二8', '三10']));
      expect(screen.queryByText(saveFailed)).toBeNull();
    },
  );

  test('保存の途中の読み直しに失敗して再試行しても、保存が終わるまで変えさせない', async () => {
    const context = await openWithChanges();
    const { failure, saves, notifyChange } = context;
    await press('録画できない番組', '三', 'この番組を優先する');
    await rowIn('録画できない番組', '二');
    saves.hold = true;
    fireEvent.click(saveButton());
    await waitFor(() => expect(saves.held).toHaveLength(1));
    fail(failure, 'field');
    notifyChange();
    await screen.findByText(trialError, undefined, { timeout: 4000 });

    recover(failure);
    retry();
    const third = await rowIn('録画する番組', '三');
    await settle();
    expect(
      within(third).getByRole<HTMLButtonElement>('button', { name: '無効にする' }).disabled,
    ).toBe(true);
    expect(saveButton().disabled).toBe(true);

    saves.hold = false;
    act(() => saves.held[0]!());
    await screen.findByText('保存しました');
    expect(sent(context)).toEqual(['一9', '二8', '三10']);
  });

  test('保存した後の割り当てを読み込めていれば、後の読み直しの失敗を、保存した後の失敗とは示さない', async () => {
    const { failure, conflictCalls, notifyChange } = await openWithChanges();
    await press('録画できない番組', '三', 'この番組を優先する');
    await rowIn('録画できない番組', '二');
    fireEvent.click(saveButton());
    await waitFor(() => expect(conflictCalls.at(-1)).toEqual([]));
    await settle();

    fail(failure, 'field');
    notifyChange();

    await screen.findByText(loadError, undefined, { timeout: 4000 });
    expect(screen.queryByText(reloadError)).toBeNull();
  });

  test('開いた予約を無効にした後の読み直しに失敗しても、再試行すると、比較から外れたことを示す', async () => {
    const { failure } = await openPage();
    await press('録画できない番組', '三', '三の操作');
    fireEvent.click(await screen.findByRole('menuitem', { name: '無効にする' }));
    await rowIn('無効にした予約', '三');
    fail(failure, 'field');
    fireEvent.click(saveButton());
    await screen.findByText(reloadError);

    recover(failure);
    retry();

    await screen.findByText(disabledAfterSave);
  });

  test.each(kinds)(
    '開いたときの読み込みに失敗したら、見つからないとは示さない ($name)',
    async ({ kind }) => {
      const { environment, ids, failure } = setup();
      fail(failure, kind);
      await open(environment, ids['三']);

      await screen.findByText(loadError);
      expect(screen.queryByText(notFound)).toBeNull();

      recover(failure);
      retry();
      await rowIn('録画できない番組', '三');
    },
  );

  test('予約の ID が正しくなければ、見つからないことを示し、再試行を置かない', async () => {
    const { environment, failure } = setup();
    fail(failure, 'field');
    failure.field = new GraphQLError('invalid reservation ID', {
      extensions: { code: 'BAD_USER_INPUT' },
    });
    await open(environment, 'unknown');

    await screen.findByText(notFound);
    expect(screen.queryByRole('button', { name: '再試行' })).toBeNull();
  });
});

test('ほかの端末で予約が変わって読み直す間も、比較と変更を出したままにする', async () => {
  const { trials, notifyChange } = await openWithChanges();
  await press('録画する番組', '一', '無効にする');
  const row = await rowIn('無効にした予約', '一');
  trials.hold = true;

  notifyChange();
  await waitFor(() => expect(trials.held).toHaveLength(1), { timeout: 4000 });
  await settle();

  // 読み込み中の表示に替えると、React は、出していた行を隠す。
  expect(row.closest('[style*="display: none"]')).toBeNull();
  expect(await rowIn('無効にした予約', '一')).toBe(row);
});
