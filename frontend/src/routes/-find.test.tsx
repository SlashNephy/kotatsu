import { act, cleanup, fireEvent, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import type { DemoRoot } from '../demo';
import { createDemoEnvironment, renderRoute } from '../test/route';
import { addRule, libraryHit, withLibraryFiles } from '../test/siteSearch';
import { Route } from './find';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

// openFind は、ライブラリの検索の結果を差し替えて、語 q の結果の画面を開く。
async function openFind(q: string, libraryFiles: Parameters<typeof withLibraryFiles>[0]) {
  await renderRoute(
    Route,
    '/find',
    `/find?q=${encodeURIComponent(q)}`,
    createDemoEnvironment(withLibraryFiles(libraryFiles)),
  );
}

describe('FindPage', () => {
  test('ライブラリのファイルを録画の下に出し、再生の画面へのリンクとフォルダを添える (#2802)', async () => {
    await openFind('こたつ', {
      hits: [libraryHit('archive', 'ドラマ/2025/こたつ探偵 第1話.ts')],
      hasMore: true,
    });

    const files = await screen.findByRole('region', { name: 'ライブラリ' });
    const link = await within(files).findByRole('link', { name: /こたつ探偵 第1話\.ts/ });
    const url = new URL(link.getAttribute('href')!, 'http://localhost');
    expect(url.pathname).toBe('/play/library');
    expect(Object.fromEntries(url.searchParams)).toEqual({
      library: 'archive',
      path: 'ドラマ/2025/こたつ探偵 第1話.ts',
    });
    expect(within(files).getByText('archive / ドラマ / 2025')).toBeTruthy();
    expect(within(files).getByText('2件以上')).toBeTruthy();
    const shown = screen.getAllByRole('region').map((region) => region.getAttribute('aria-label'));
    expect(shown.slice(0, 3)).toEqual(['録画', 'ライブラリ', '録画のルール']);
  });

  test('ライブラリのファイルだけが一致したら、一致するものがないとは示さない (#2802)', async () => {
    await openFind('zzzzzz', { hits: [libraryHit('archive', 'zzzzzz.ts')] });

    expect(await screen.findByRole('link', { name: /zzzzzz\.ts/ })).toBeTruthy();
    expect(screen.queryByText('一致するものはありません')).toBeNull();
  });

  test('ライブラリにも一致するものがなければ、そう示す (#2802)', async () => {
    await openFind('zzzzzz', { hits: [] });

    expect(await screen.findByText('一致するものはありません')).toBeTruthy();
    expect(screen.queryByRole('region')).toBeNull();
  });

  test('最後まで探せなかったライブラリがあれば、名前を示す (#2802)', async () => {
    await openFind('こたつ探偵', { hits: [], incompleteLibraries: ['archive', 'drive'] });

    const files = await screen.findByRole('region', { name: 'ライブラリ' });
    expect(
      await within(files).findByText('最後まで探せなかったライブラリがあります: archive、drive'),
    ).toBeTruthy();
  });

  test('ライブラリを探せなくても、ほかの種類の結果を出す (#2802)', async () => {
    await openFind('こたつ探偵', new Error('failed'));

    const files = await screen.findByRole('region', { name: 'ライブラリ' });
    expect(await within(files).findByRole('alert')).toBeTruthy();
    expect(screen.getByRole('region', { name: '録画のルール' })).toBeTruthy();
  });

  test('語で、番組、録画、ライブラリ、予約、ルールをまとめて探し、種類ごとに一覧へのリンクを付ける', async () => {
    await renderRoute(
      Route,
      '/find',
      '/find?q=%E3%81%93%E3%81%9F%E3%81%A4%E6%8E%A2%E5%81%B5',
      createDemoEnvironment(),
    );

    const rules = await screen.findByRole('region', { name: '録画のルール' });
    expect(within(rules).getByRole('link', { name: /^こたつ探偵/ })).toBeTruthy();
    // ルールの一覧で、同じ語で絞り込める。
    expect(within(rules).getByRole('link', { name: 'すべて見る' }).getAttribute('href')).toBe(
      '/rules?q=%E3%81%93%E3%81%9F%E3%81%A4%E6%8E%A2%E5%81%B5',
    );
    // 番組の一覧は、語を番組名のキーワードにして番組検索で見る。
    const programs = screen.getByRole('region', { name: '番組' });
    expect(within(programs).getByRole('link', { name: 'すべて見る' }).getAttribute('href')).toMatch(
      /^\/search\?conditions=/,
    );
    // 種類は、録画、ルール、予約、番組の順に並べる。
    const order = ['録画', '録画のルール', '視聴ルール', '録画予約', '視聴予約', '番組'];
    const shown = screen.getAllByRole('region').map((region) => region.getAttribute('aria-label'));
    expect(shown).toEqual(order.filter((name) => shown.includes(name)));
    expect(shown.length).toBeGreaterThan(1);
    // 入力欄には、探した語を入れておく。
    expect(
      (
        screen.getByRole('textbox', {
          name: '番組、録画、ライブラリ、予約、ルールを検索',
        }) as HTMLInputElement
      ).value,
    ).toBe('こたつ探偵');
  });

  test('一致するものがなければ、そう示す', async () => {
    await renderRoute(Route, '/find', '/find?q=zzzzzz', createDemoEnvironment());

    expect(await screen.findByText('一致するものはありません')).toBeTruthy();
  });

  test('語がなければ、探さずに使い方を示す', async () => {
    await renderRoute(Route, '/find', '/find', createDemoEnvironment());

    expect(
      await screen.findByText(
        '探す語を入れると、番組、録画、ライブラリ、予約、ルールをまとめて探します',
      ),
    ).toBeTruthy();
  });

  // countingEnvironment は、検索の結果の問い合わせを数えるデモの環境を作る。
  function countingEnvironment() {
    const state: { demo: DemoRoot; sent: number } = { demo: {}, sent: 0 };
    const environment = createDemoEnvironment(
      (root) => {
        state.demo = root;

        return {};
      },
      {
        hold: (request) => {
          state.sent += request.name === 'findSiteSearchQuery' ? 1 : 0;

          return false;
        },
      },
    );

    return { state, environment };
  }

  const url = `/find?q=${encodeURIComponent('こたつ探偵')}`;
  const added = { name: /^こたつ探偵の再放送/ };

  test('同じ語の結果を開き直したら、再取得して、増えたルールを足す', async () => {
    const { state, environment } = countingEnvironment();
    await renderRoute(Route, '/find', url, environment);
    await screen.findByRole('region', { name: '録画のルール' });
    expect(state.sent).toBe(1);
    cleanup();
    addRule(state.demo, 'こたつ探偵の再放送');

    await renderRoute(Route, '/find', url, environment);

    expect(state.sent).toBe(2);
    expect(await screen.findByRole('link', added)).toBeTruthy();
  });

  test('結果を開いたまま同じ語で Enter を押したら、再取得する', async () => {
    const { state, environment } = countingEnvironment();
    await renderRoute(Route, '/find', url, environment);
    await screen.findByRole('region', { name: '録画のルール' });
    addRule(state.demo, 'こたつ探偵の再放送');

    await act(async () => {
      fireEvent.submit(screen.getByRole('search'));
    });

    expect(state.sent).toBe(2);
    expect(await screen.findByRole('link', added)).toBeTruthy();
  });

  // サーバーは、ライブラリを探すたびにフォルダをたどるか、Google Drive に問い合わせる (設計書 10.3)。
  test('同じ語で Enter を押しても、ライブラリのファイルは再取得しない', async () => {
    const sent: string[] = [];
    await renderRoute(
      Route,
      '/find',
      url,
      createDemoEnvironment(
        withLibraryFiles({ hits: [libraryHit('archive', 'こたつ探偵 第1話.ts')] }),
        {
          hold: (request) => {
            sent.push(request.name);

            return false;
          },
        },
      ),
    );
    await screen.findByRole('link', { name: /こたつ探偵 第1話\.ts/ });

    await act(async () => {
      fireEvent.submit(screen.getByRole('search'));
    });

    expect(sent.filter((name) => name === 'findSiteSearchQuery')).toHaveLength(2);
    expect(sent.filter((name) => name === 'SiteSearchLibraryFilesQuery')).toHaveLength(1);
  });

  test('探すのに失敗した後で同じ語で Enter を押したら、探し直して結果を出す', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    let failing = true;
    const environment = createDemoEnvironment((root) => {
      const { siteSearch } = root as { siteSearch: (args: { query: string }) => object };

      return {
        siteSearch: (args: { query: string }) => {
          if (failing) {
            throw new Error('failed');
          }

          return siteSearch(args);
        },
      };
    });
    await renderRoute(Route, '/find', url, environment);
    await screen.findByRole('alert');
    failing = false;

    await act(async () => {
      fireEvent.submit(screen.getByRole('search'));
    });

    expect(await screen.findByRole('region', { name: '録画のルール' })).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  test('結果を開いたまま別の語で Enter を押したら、1 回だけ問い合わせる', async () => {
    const { state, environment } = countingEnvironment();
    await renderRoute(Route, '/find', url, environment);
    await screen.findByRole('region', { name: '録画のルール' });

    fireEvent.change(screen.getByRole('textbox'), { target: { value: 'zzzzzz' } });
    await act(async () => {
      fireEvent.submit(screen.getByRole('search'));
    });

    expect(await screen.findByText('一致するものはありません')).toBeTruthy();
    expect(state.sent).toBe(2);
  });

  test('番組の詳細を開いて閉じても、再取得しない', async () => {
    const { state, environment } = countingEnvironment();
    const { router } = await renderRoute(Route, '/find', url, environment);
    await screen.findByRole('region', { name: '録画のルール' });
    await act(async () => {
      fireEvent.submit(screen.getByRole('search'));
    });
    expect(state.sent).toBe(2);

    const programs = screen.getByRole('region', { name: '番組' });
    await act(async () => {
      fireEvent.click(within(programs).getAllByRole('link', { name: /こたつ探偵/ })[0]!);
    });
    expect(router.state.location.search).toHaveProperty('program');
    await act(() => router.navigate({ to: '/find', search: { q: 'こたつ探偵' } }));

    expect(state.sent).toBe(2);
  });

  // サーバーは、終了時刻が未定の番組の endAt に、開始の 1 ミリ秒後を返す。
  test('終了時刻が未定の番組と視聴予約は、終わりの時刻の代わりに未定と出す', async () => {
    type Page = { edges: { node: { startAt: string } }[] };
    const environment = createDemoEnvironment((root) => ({
      siteSearch: (args: { query: string }) => {
        const found = (
          root['siteSearch'] as (args: { query: string }) => {
            programs: (args: { first: number }) => Page;
          }
        )(args);
        const page = found.programs({ first: 1 });
        const program = {
          ...page.edges[0]!.node,
          endAt: new Date(Date.parse(page.edges[0]!.node.startAt) + 1).toISOString(),
          endUndecided: true,
        };

        return {
          ...found,
          programs: { ...page, edges: [{ ...page.edges[0]!, node: program }] },
          watchReservations: { nodes: [{ program }], totalCount: 1 },
        };
      },
    }));
    await renderRoute(Route, '/find', `/find?q=${encodeURIComponent('こたつ探偵')}`, environment);

    for (const name of ['番組', '視聴予約']) {
      const section = await screen.findByRole('region', { name });
      expect(within(section).getByText(/〜/).textContent).toMatch(/ \d{2}:\d{2} 〜 終了未定/);
    }
  });
});
