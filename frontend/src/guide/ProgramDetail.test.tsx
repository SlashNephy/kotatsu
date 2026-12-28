import { act, cleanup, fireEvent, screen, within } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { Environment, Network, RecordSource, Store, type GraphQLResponse } from 'relay-runtime';

import { documentText } from '../demo/documents';
import { createRootValue } from '../demo/data';
import { generatePrograms } from '../demo/epg';
import { createEventHub } from '../demo/events';
import { createExecutor } from '../demo/executor';
import { createDemoEnvironment, renderWithRouter } from '../test/route';
import { ProgramDetail } from './ProgramDetail';

const now = Date.UTC(2026, 10, 11, 3, 0);

// 番組の詳細は、放送が終わったか、予約できるかを実際の時計で決めるので、時計を now に止める。
// 止めないと、選んだ番組が実際の日付で過去になったときに、予約のボタンが出ずに落ちる。
// 待ち合わせのタイマーは本物のまま使うので、止めるのは Date だけにする。
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(now);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

// Harness は、番組の詳細を開き閉じするボタンを置く。
function Harness({ programId }: { programId: string }) {
  const [opened, setOpened] = useState(true);

  return (
    <>
      <button type="button" onClick={() => setOpened(true)}>
        開く
      </button>
      <ProgramDetail programId={opened ? programId : undefined} onClose={() => setOpened(false)} />
    </>
  );
}

describe('ProgramDetail', () => {
  test('予約した番組を開き直すと、読み直しを待たずに予約済みを出す (#1421)', async () => {
    // 2 日後に始まる番組を、録画予約していない状態から予約する。
    const program = generatePrograms(now).find(
      (item) => item.start > now + 2 * 24 * 60 * 60_000 && item.isFree,
    )!;
    let opens = 0;
    const environment = createDemoEnvironment(
      {},
      {
        now,
        // 開き直したときの読み直しには、応答を返さない。
        hold: (request) => request.name === 'ProgramDetailQuery' && ++opens > 1,
      },
    );
    await renderWithRouter(<Harness programId={program.id} />, environment);
    fireEvent.click(await screen.findByRole('button', { name: '録画予約' }));
    // 予約すると、詳細を閉じる。
    await vi.waitFor(() => expect(screen.queryByText(program.name)).toBeNull());

    await act(async () => fireEvent.click(screen.getByRole('button', { name: '開く' })));

    expect(screen.queryByText('読み込んでいます')).toBeNull();
    expect(screen.getByRole('button', { name: '録画予約済み' })).toBeTruthy();
  });

  test('ルールで入った予約は「ルール録画予約済み」とし、もとになったルールを ▾ のメニューから開ける', async () => {
    // デモは、地上波の「縁側の午後」を録るルールを最初から持ち、ルール予約を入れている。
    const program = generatePrograms(now).find(
      (item) =>
        item.name.includes('縁側の午後') &&
        item.service.channelType.type === 'GR' &&
        item.start > now,
    )!;
    const environment = createDemoEnvironment({}, { now });

    await renderWithRouter(<Harness programId={program.id} />, environment);
    expect(await screen.findByRole('button', { name: 'ルール録画予約済み' })).toBeTruthy();
    expect(screen.queryByText(/ルールで予約/)).toBeNull();
    await act(async () =>
      fireEvent.click(screen.getByRole('button', { name: '録画予約のほかの操作' })),
    );
    expect(await screen.findByText('関連するルール')).toBeTruthy();
    const item = screen.getByRole('menuitem', { name: '縁側の午後' });
    expect(item.getAttribute('href')).toMatch(/^\/rules\/[^/]+$/);
    // ルールが 1 件なら、どのルールの設定を使うかは明らかなので、注記を添えない。
    expect(screen.queryByText('このルールが使用されています')).toBeNull();
  });

  test('複数のルールに一致した予約は、録画の設定に使う最も古いルールに「このルールが使用されています」と添える', async () => {
    const program = generatePrograms(now).find(
      (item) =>
        item.name.includes('縁側の午後') &&
        item.service.channelType.type === 'GR' &&
        item.start > now,
    )!;
    const environment = createDemoEnvironment({}, { now });
    // デモの「縁側の午後」のルールより後に、同じ番組に一致するルールを足す。
    await new Promise<void>((resolve, reject) =>
      environment
        .getNetwork()
        .execute(
          {
            id: null,
            cacheID: 'ProgramDetailTestCreateRule',
            name: 'ProgramDetailTestCreateRule',
            operationKind: 'mutation',
            text: 'mutation { createRule(input: { name: "縁側の午後 (全局)", conditions: { keywords: [{ text: "縁側の午後", fields: [NAME] }] } }) { id } }',
            metadata: {},
          },
          {},
          {},
        )
        .subscribe({ complete: resolve, error: reject }),
    );

    await renderWithRouter(<Harness programId={program.id} />, environment);
    await act(async () =>
      fireEvent.click(await screen.findByRole('button', { name: '録画予約のほかの操作' })),
    );
    const [oldest, newer] = await screen.findAllByRole('menuitem', { name: /^縁側の午後/ });
    expect(within(oldest!).getByText('このルールが使用されています')).toBeTruthy();
    expect(within(newer!).queryByText('このルールが使用されています')).toBeNull();
  });

  test('ドラマの番組には、番組名の横のメニューに、作品名で Filmarks を探すリンクを出し、ほかのジャンルには出さない (#1650)', async () => {
    const programs = generatePrograms(now);
    const drama = programs.find((item) => item.genres.some((genre) => genre.lv1 === 3))!;
    const news = programs.find((item) => item.genres.every((genre) => genre.lv1 === 0))!;
    const environment = createDemoEnvironment({}, { now });

    await renderWithRouter(<Harness programId={drama.id} />, environment);
    await act(async () =>
      fireEvent.click(await screen.findByRole('button', { name: 'ほかのサイトで検索' })),
    );
    const item = await screen.findByRole('menuitem', { name: 'Filmarksで検索' });
    expect(item.getAttribute('href')).toBe(
      `https://filmarks.com/search/dramas?q=${encodeURIComponent(drama.workTitle)}`,
    );
    cleanup();

    await renderWithRouter(<Harness programId={news.id} />, environment);
    await screen.findByText(news.name);
    // 地上波の局の番組なら、見逃し配信で探すリンクがあるので、メニューは出る。
    const menu = screen.queryByRole('button', { name: 'ほかのサイトで検索' });
    if (menu !== null) {
      await act(async () => fireEvent.click(menu));
    }
    expect(screen.queryByRole('menuitem', { name: 'Filmarksで検索' })).toBeNull();
  });
});

describe('作品に結びつかなかったドラマの番組の「作品を決める」(#3065、設計書 3.9)', () => {
  const programs = generatePrograms(now);
  const longEnough = (item: (typeof programs)[number]) => item.end - item.start >= 10 * 60_000;
  const upcomingDrama = programs.find(
    (item) => item.genres[0]?.lv1 === 3 && item.start > now && longEnough(item),
  )!;
  // render は、連携を linking にし、ログイン中のユーザーのロールを role にして、番組 program の詳細を開く。
  const render = async (
    program: (typeof programs)[number],
    { linking = true, role = 'ADMIN', sent = [] as unknown[] } = {},
  ) => {
    const environment = createDemoEnvironment(
      (root) => {
        const call = (name: string) => (root[name] as () => Record<string, unknown>)();

        return {
          systemSettings: () => ({ ...call('systemSettings'), dramaLinkingEnabled: linking }),
          viewer: () => ({ ...call('viewer'), role }),
          updateDramaTitleOverride: ({ input }: { input: unknown }) => {
            sent.push(input);

            return [];
          },
        };
      },
      { now },
    );
    await renderWithRouter(<Harness programId={program.id} />, environment);
    await screen.findByText(program.name);
  };

  test('管理者は、番組名の作品名に結びつける作品を決め、決めたことを消せる', async () => {
    const sent: unknown[] = [];
    await render(upcomingDrama, { sent });

    const openDialog = async () => {
      const unlinked = within(screen.getByTestId('drama-unlinked'));
      fireEvent.click(unlinked.getByRole('button', { name: `${upcomingDrama.name}の操作` }));
      fireEvent.click(await screen.findByRole('menuitem', { name: '作品を決める' }));
    };
    await openDialog();
    fireEvent.change(await screen.findByRole('textbox', { name: 'TMDBの作品のIDかURL' }), {
      target: { value: 'https://www.themoviedb.org/tv/331304' },
    });
    await act(async () => fireEvent.click(screen.getByRole('button', { name: '結びつける' })));
    await screen.findByText('保存しました。次の照合で反映します');
    // どの作品にも結びつけないと決めた番組も、結びついていない番組として出る。ここから検索に戻せる。
    await openDialog();
    const reset = await screen.findByRole('button', { name: '検索に戻す' });
    await act(async () => fireEvent.click(reset));
    await vi.waitFor(() => expect(sent).toHaveLength(2));

    expect(sent).toMatchObject([
      { programName: upcomingDrama.name, tmdbSeriesId: 331304 },
      { programName: upcomingDrama.name, reset: true },
    ]);
  });

  test.each([
    { name: '一般のユーザーが開いた', options: { role: 'MEMBER' }, pick: upcomingDrama },
    { name: '連携を使っていない', options: { linking: false }, pick: upcomingDrama },
    {
      name: '最初のジャンルがドラマでない',
      options: {},
      pick: programs.find((item) => item.genres[0]?.lv1 !== 3 && item.start > now)!,
    },
    {
      name: 'アーカイブに移した番組である',
      options: {},
      pick: programs.find(
        (item) => item.genres[0]?.lv1 === 3 && item.end <= now && longEnough(item),
      )!,
    },
  ])('$nameときには出さない', async ({ options, pick }) => {
    await render(pick, options);

    expect(screen.queryByTestId('drama-unlinked')).toBeNull();
  });
});

describe('競合した予約 (#2559)', () => {
  test('チューナーを取り合う相手がいなくても、録画できない見込みを警告で出す', async () => {
    // 地上波のチューナーは 2 台なので、同じ時刻に放送している 3 つの番組を予約すると、1 つは録れない。デモは相手を返さない。
    const executor = createExecutor(createRootValue(createEventHub(), now));
    const programs = generatePrograms(now);
    const at = now + 3 * 24 * 60 * 60_000;
    const overlapping = programs
      .filter((item) => item.service.channelType.type === 'GR' && item.start <= at && item.end > at)
      .slice(0, 3);
    expect(overlapping).toHaveLength(3);
    for (const program of overlapping) {
      await executor.execute(
        'mutation ($program: ID!) { createProgramReservation(input: { program: $program }) { id } }',
        { program: program.id },
      );
    }
    let conflicted: string | undefined;
    for (const program of overlapping) {
      const result = (await executor.execute(
        'query ($id: ID!) { node(id: $id) { ... on Program { reservation { assignment { state } } } } }',
        { id: program.id },
      )) as { data: { node: { reservation: { assignment: { state: string } } | null } } };
      if (result.data.node.reservation?.assignment.state === 'CONFLICT') {
        conflicted = program.id;
      }
    }
    expect(conflicted).toBeDefined();
    const environment = new Environment({
      network: Network.create(
        async (request, variables) =>
          (await executor.execute(documentText(request), variables)) as GraphQLResponse,
      ),
      store: new Store(new RecordSource()),
    });
    await renderWithRouter(<Harness programId={conflicted!} />, environment);

    expect(
      await screen.findByText(
        'チューナーが足りず、録画できない見込みです。録るには重なっている予約を見直してください',
      ),
    ).toBeTruthy();
  });
});

describe('開いたまま放送の始まりと終わりを過ぎる (#2556)', () => {
  // wakeAt は、時計を at に進め、画面がまた見えるようになったことにする。端末のスリープの後と同じく、時刻を確認し直す。
  const wakeAt = async (at: number) => {
    vi.setSystemTime(at);
    await act(async () => document.dispatchEvent(new Event('visibilitychange')));
  };

  test('始まったら「ライブ視聴」を出し、終わったら録画予約を出さない', async () => {
    // 1 時間後に始まる無料の番組を、予約していない状態で開く。
    const program = generatePrograms(now).find(
      (item) => item.start > now + 60 * 60_000 && item.isFree && !item.endUndecided,
    )!;
    const environment = createDemoEnvironment({}, { now });
    await renderWithRouter(<Harness programId={program.id} />, environment);
    const reserve = await screen.findByRole('button', { name: '録画予約' });
    expect(screen.queryByRole('link', { name: 'ライブ視聴' })).toBeNull();

    await wakeAt(program.start + 60_000);
    expect(screen.getByRole('link', { name: 'ライブ視聴' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '録画予約' })).toBe(reserve);

    await wakeAt(program.end + 60_000);
    expect(screen.queryByRole('link', { name: 'ライブ視聴' })).toBeNull();
    expect(screen.queryByRole('button', { name: '録画予約' })).toBeNull();
    expect(screen.getByRole('button', { name: '同じ番組名で検索' })).toBeTruthy();
  });

  test('押していたボタンが消えても、フォーカスを詳細の中に残す', async () => {
    const program = generatePrograms(now).find(
      (item) => item.start > now + 60 * 60_000 && item.isFree && !item.endUndecided,
    )!;
    const environment = createDemoEnvironment({}, { now });
    await renderWithRouter(<Harness programId={program.id} />, environment);
    const reserve = await screen.findByRole('button', { name: '録画予約' });
    reserve.focus();

    await wakeAt(program.end + 60_000);

    expect(screen.queryByRole('button', { name: '録画予約' })).toBeNull();
    expect(document.activeElement).not.toBe(document.body);
    expect(document.activeElement?.contains(screen.getByText(program.name))).toBe(true);
  });
});
