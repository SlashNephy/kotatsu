import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { Environment, Network, RecordSource, Store, type GraphQLResponse } from 'relay-runtime';
import { afterEach, describe, expect, test } from 'vitest';

import { emptyKeyword } from '../conditions/form';
import { documentText } from '../demo/documents';
import { createRootValue } from '../demo/data';
import { createEventHub } from '../demo/events';
import { createExecutor } from '../demo/executor';
import { createDemoEnvironment, renderRoute } from '../test/route';
import { startSearchState } from '../search/searchParams';
import { Route } from './search';

afterEach(() => {
  cleanup();
});

// keywordConditions は、番組名のキーワード text だけの条件 (URL のクエリの形)。
function keywordConditions(text: string) {
  return { keywords: [{ ...emptyKeyword(), text }] };
}

// archiveSwitch は、「過去の放送を含める」のスイッチ。
function archiveSwitch(): HTMLInputElement {
  return screen.getByRole('switch', { name: '過去の放送を含める' });
}

// describedText は、欄の aria-describedby が指す要素の文字を、つないで返す。
function describedText(element: HTMLElement): string {
  return (element.getAttribute('aria-describedby') ?? '')
    .split(' ')
    .map((id) => document.getElementById(id)?.textContent ?? '')
    .join(' ');
}

describe('SearchPage', () => {
  test('ヘッダーの検索から開いたら、渡した言葉で、過去の放送を含めずに探す (#1627)', async () => {
    const { router } = await renderRoute(Route, '/search', '/', createDemoEnvironment());
    await act(() =>
      router.navigate({ to: '/search', search: { conditions: keywordConditions('ニュース') } }),
    );

    expect(await screen.findByDisplayValue('ニュース')).toBeTruthy();
    expect(archiveSwitch().checked).toBe(false);
  });

  test('番組の詳細から同じ名前で探すときは、過去の放送も含める (#1121)', async () => {
    const { router } = await renderRoute(Route, '/search', '/', createDemoEnvironment());
    await act(() =>
      router.navigate({
        to: '/search',
        search: { conditions: keywordConditions('ニュース'), archive: 30 },
      }),
    );

    expect(await screen.findByDisplayValue('ニュース')).toBeTruthy();
    expect(archiveSwitch().checked).toBe(true);
  });

  test('番組検索の画面のまま探し直したら、新しい条件で始め直す (#1627)', async () => {
    const { router } = await renderRoute(Route, '/search', '/', createDemoEnvironment());
    await act(() =>
      router.navigate({
        to: '/search',
        search: { conditions: keywordConditions('ニュース'), archive: 30 },
      }),
    );
    expect(await screen.findByDisplayValue('ニュース')).toBeTruthy();
    expect(archiveSwitch().checked).toBe(true);

    await act(() =>
      router.navigate({ to: '/search', search: { conditions: keywordConditions('アニメ') } }),
    );

    expect(await screen.findByDisplayValue('アニメ')).toBeTruthy();
    expect(screen.queryByDisplayValue('ニュース')).toBeNull();
    expect(archiveSwitch().checked).toBe(false);
  });

  test('打った条件で、URL を置き換える (#2146)', async () => {
    const { router } = await renderRoute(Route, '/search', '/search', createDemoEnvironment());
    const historyLength = router.history.length;

    fireEvent.change(await screen.findByRole('textbox', { name: '含めるキーワード（1行目）' }), {
      target: { value: 'ドラマ' },
    });

    await waitFor(() =>
      expect(router.state.location.search).toEqual({ conditions: keywordConditions('ドラマ') }),
    );
    // 打つたびに履歴を積まない。
    expect(router.history.length).toBe(historyLength);
  });

  test('URL の条件と過去の放送の日数で、探し始める (#2146)', async () => {
    await renderRoute(
      Route,
      '/search',
      `/search?${new URLSearchParams({
        conditions: JSON.stringify(keywordConditions('ニュース')),
        archive: '7',
      })}`,
      createDemoEnvironment(),
    );

    expect(await screen.findByDisplayValue('ニュース')).toBeTruthy();
    expect(archiveSwitch().checked).toBe(true);
    expect(screen.getByRole('textbox', { name: '過去の放送を探す日数' })).toHaveProperty(
      'value',
      '直近7日',
    );
  });

  test('同じ条件で探し直したときも、打ちかけの入力を破棄して始め直す (#1627、#2146)', async () => {
    const { router } = await renderRoute(Route, '/search', '/', createDemoEnvironment());
    await act(() =>
      router.navigate({ to: '/search', search: { conditions: keywordConditions('ニュース') } }),
    );
    fireEvent.change(await screen.findByDisplayValue('ニュース'), { target: { value: 'ドラマ' } });

    // ヘッダーの検索と同じく、始めた時刻を状態に載せる。移る先の読み込みは待たない。
    act(() => {
      void router.navigate({
        to: '/search',
        search: { conditions: keywordConditions('ニュース') },
        state: startSearchState(),
      });
    });

    expect(await screen.findByDisplayValue('ニュース')).toBeTruthy();
    expect(screen.queryByDisplayValue('ドラマ')).toBeNull();
  });

  test('URL を書き換えた後も、打ちかけの行を残す (#2146)', async () => {
    const { router } = await renderRoute(Route, '/search', '/search', createDemoEnvironment());
    fireEvent.change(await screen.findByRole('textbox', { name: '含めるキーワード（1行目）' }), {
      target: { value: 'ドラマ ' },
    });
    const [addKeyword] = screen.getAllByRole('button', { name: 'キーワードを追加' });
    fireEvent.click(addKeyword!);

    await waitFor(() =>
      expect(router.state.location.search).toEqual({ conditions: keywordConditions('ドラマ') }),
    );

    // 末尾の空白と、足した空の行は、URL には載せないが、入力には残す。
    expect(
      screen
        .getAllByRole<HTMLInputElement>('textbox', { name: /^含めるキーワード（/ })
        .map((input) => input.value),
    ).toEqual(['ドラマ ', '']);
  });

  test('詳細を開いて閉じ、条件を変えた後に戻ったら、戻った先の URL の条件で始め直す (#2342)', async () => {
    // searches は、番組の検索を問い合わせた回数。
    let searches = 0;
    const { router } = await renderRoute(
      Route,
      '/search',
      '/search',
      createDemoEnvironment(
        {},
        {
          hold: (request) => {
            if (request.name === 'searchProgramsQuery') {
              searches++;
            }

            return false;
          },
        },
      ),
    );
    const keyword = async () =>
      (await screen.findByRole<HTMLInputElement>('textbox', { name: '含めるキーワード（1行目）' }))
        .value;
    fireEvent.change(await screen.findByRole('textbox', { name: '含めるキーワード（1行目）' }), {
      target: { value: 'ニュース' },
    });
    await waitFor(() =>
      expect(router.state.location.search).toEqual({ conditions: keywordConditions('ニュース') }),
    );

    // 番組を開き、詳細を閉じる。どちらも履歴に項目を足す。
    const [program] = await screen.findAllByRole('button', { name: /こたつニュース/ });
    fireEvent.click(program!);
    await waitFor(() => expect(router.state.location.search.program).toBeDefined());
    const opened = router.state.location.search;
    fireEvent.keyDown(await screen.findByRole('dialog'), { key: 'Escape' });
    await waitFor(() => expect(router.state.location.search.program).toBeUndefined());

    // 別の語を打つと、今の項目の URL を置き換える。
    fireEvent.change(await screen.findByRole('textbox', { name: '含めるキーワード（1行目）' }), {
      target: { value: 'アニメ' },
    });
    await waitFor(() =>
      expect(router.state.location.search).toEqual({ conditions: keywordConditions('アニメ') }),
    );

    // 戻ると、番組を開いた項目の条件で、入力を始め直す。
    const searchesBeforeBack = searches;
    act(() => router.history.back());
    await waitFor(() => expect(router.state.location.search).toEqual(opened));
    await waitFor(async () => expect(await keyword()).toBe('ニュース'));
    // 入力が止まった後も、戻った先の URL を、置き換える前の語で書き換えない。
    await act(() => new Promise((resolve) => setTimeout(resolve, 600)));
    expect(router.state.location.search).toEqual(opened);
    // 戻った項目に残した、同じ条件の結果を出し、検索し直さない (#2146)。
    expect(searches).toBe(searchesBeforeBack);
    expect(screen.getAllByRole('button', { name: /こたつニュース/ }).length).toBeGreaterThan(0);

    // 進むと、置き換えた条件に戻す。
    act(() => router.history.forward());
    await waitFor(() =>
      expect(router.state.location.search).toEqual({ conditions: keywordConditions('アニメ') }),
    );
    await waitFor(async () => expect(await keyword()).toBe('アニメ'));
    // 番組を開いた項目の URL は置き換えない。
    act(() => router.history.back());
    await waitFor(() => expect(router.state.location.search).toEqual(opened));
    await waitFor(async () => expect(await keyword()).toBe('ニュース'));
  }, 20_000);

  test('戻った後に、戻る前と同じ語をもう一度入力すると、検索し直す', async () => {
    // searches は、番組の検索を問い合わせた回数。
    let searches = 0;
    const { router } = await renderRoute(
      Route,
      '/search',
      '/search',
      createDemoEnvironment(
        {},
        {
          hold: (request) => {
            if (request.name === 'searchProgramsQuery') {
              searches++;
            }

            return false;
          },
        },
      ),
    );
    const input = () =>
      screen.getByRole<HTMLInputElement>('textbox', { name: '含めるキーワード（1行目）' });
    await screen.findByRole('textbox', { name: '含めるキーワード（1行目）' });
    fireEvent.change(input(), { target: { value: 'ニュース' } });
    await screen.findAllByRole('button', { name: /こたつニュース/ });
    // 別の語で検索した項目を履歴に足す。上のヘッダーから検索したときと同じ。
    await act(() =>
      router.navigate({ to: '/search', search: { conditions: keywordConditions('アニメ') } }),
    );
    await screen.findAllByRole('button', { name: /アニメ/ });
    act(() => router.history.back());
    await screen.findAllByRole('button', { name: /こたつニュース/ });
    expect(input().value).toBe('ニュース');

    const before = searches;
    // 入力が止まる前に元の語に戻したら、検索し直さず、残した結果を出し続ける。
    fireEvent.change(input(), { target: { value: 'ニュースの' } });
    fireEvent.change(input(), { target: { value: 'ニュース' } });
    await act(() => new Promise((resolve) => setTimeout(resolve, 600)));
    expect(searches).toBe(before);

    fireEvent.change(input(), { target: { value: 'アニメ' } });

    await screen.findAllByRole('button', { name: /アニメ/ });
    expect(screen.queryByRole('button', { name: /こたつニュース/ })).toBeNull();
    expect(searches).toBe(before + 1);
  }, 20_000);

  test('打った条件で探す前に戻った先が、同じ条件の結果を残していたら、探さずにその結果を出す (#2342)', async () => {
    // searches は、番組の検索を問い合わせた回数。
    let searches = 0;
    const { router } = await renderRoute(
      Route,
      '/search',
      '/search',
      createDemoEnvironment(
        {},
        {
          hold: (request) => {
            if (request.name === 'searchProgramsQuery') {
              searches++;
            }

            return false;
          },
        },
      ),
    );
    const input = () =>
      screen.getByRole<HTMLInputElement>('textbox', { name: '含めるキーワード（1行目）' });
    fireEvent.change(await screen.findByRole('textbox', { name: '含めるキーワード（1行目）' }), {
      target: { value: 'ニュース' },
    });
    await waitFor(() =>
      expect(router.state.location.search).toEqual({ conditions: keywordConditions('ニュース') }),
    );
    const [program] = await screen.findAllByRole('button', { name: /こたつニュース/ });
    fireEvent.click(program!);
    await waitFor(() => expect(router.state.location.search.program).toBeDefined());
    const opened = router.state.location.search;
    fireEvent.keyDown(await screen.findByRole('dialog'), { key: 'Escape' });
    await waitFor(() => expect(router.state.location.search.program).toBeUndefined());
    fireEvent.change(input(), { target: { value: 'アニメ' } });
    await waitFor(() =>
      expect(router.state.location.search).toEqual({ conditions: keywordConditions('アニメ') }),
    );
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: /こたつニュース/ })).toBeNull(),
    );

    // 戻った先と同じ語を打ち、探し始める前に戻る。
    fireEvent.change(input(), { target: { value: 'ニュース' } });
    const searchesBeforeBack = searches;
    act(() => router.history.back());
    await waitFor(() => expect(router.state.location.search).toEqual(opened));
    await act(() => new Promise((resolve) => setTimeout(resolve, 600)));

    expect(input().value).toBe('ニュース');
    expect(searches).toBe(searchesBeforeBack);
  }, 20_000);
});

describe('条件を変えた後の検索の失敗 (#2554)', () => {
  // renderFailing は、キーワードに「失敗」を含む検索だけを失敗させる、デモの環境で検索の画面を描く。
  const renderFailing = async () => {
    const executor = createExecutor(createRootValue(createEventHub(), Date.now()));
    const environment = new Environment({
      network: Network.create(async (request, variables) => {
        if (request.name === 'searchProgramsQuery' && JSON.stringify(variables).includes('失敗')) {
          throw new Error('failed');
        }

        return (await executor.execute(documentText(request), variables)) as GraphQLResponse;
      }),
      store: new Store(new RecordSource()),
    });
    await renderRoute(Route, '/search', '/search', environment);
    const input = await screen.findByRole('textbox', { name: '含めるキーワード（1行目）' });

    return (text: string) => fireEvent.change(input, { target: { value: text } });
  };

  test('前の条件の結果が残るときは、前の条件の結果だと示し、その続きを読ませない', async () => {
    const type = await renderFailing();
    // デモの番組表で、1 ページ (50 件) に収まらないほど見つかる語。
    type('こたつ');
    expect(await screen.findByRole('button', { name: 'さらに読み込む' })).toBeTruthy();

    type('失敗');

    expect(await screen.findByRole('alert')).toBeTruthy();
    expect(screen.getByText('前の条件の結果です。今の条件では検索できませんでした')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'さらに読み込む' })).toBeNull();
  });

  test('失敗の後に打ち直したら、検索する前の条件に、前の失敗を出さない', async () => {
    const type = await renderFailing();
    type('こたつ');
    expect(await screen.findByRole('button', { name: 'さらに読み込む' })).toBeTruthy();
    type('失敗');
    expect(await screen.findByRole('alert')).toBeTruthy();

    // 入力が止まって検索するまで (400ms) の間に確認する。
    type('こたつ探偵');

    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.queryByText('前の条件の結果です。今の条件では検索できませんでした')).toBeNull();
  });

  test('前の条件の 0 件の表示を、今の条件の失敗と一緒に出さない', async () => {
    const type = await renderFailing();
    type('見つからない語');
    expect(await screen.findByText('条件に一致する番組はありません')).toBeTruthy();

    type('失敗');

    expect(await screen.findByRole('alert')).toBeTruthy();
    expect(screen.queryByText('条件に一致する番組はありません')).toBeNull();
  });
});

describe('検索の失敗の後に同じ条件で読み直す (#2555)', () => {
  // renderSearch は、failure が返す失敗で searchProgramsQuery を失敗させ、ほかはデモの環境で応える検索の画面を描く。
  // failure が null を返す間は失敗させない。送った検索の数を searches で返す。
  const renderSearch = async (failure: () => GraphQLResponse | Error | null) => {
    const executor = createExecutor(createRootValue(createEventHub(), Date.now()));
    const counter = { searches: 0 };
    const environment = new Environment({
      network: Network.create(async (request, variables) => {
        if (request.name === 'searchProgramsQuery') {
          counter.searches++;
          const failed = failure();
          if (failed instanceof Error) {
            throw failed;
          }
          if (failed !== null) {
            return failed;
          }
        }

        return (await executor.execute(documentText(request), variables)) as GraphQLResponse;
      }),
      store: new Store(new RecordSource()),
    });
    await renderRoute(Route, '/search', '/search', environment);
    const input = await screen.findByRole('textbox', { name: '含めるキーワード（1行目）' });

    return {
      type: (text: string) => fireEvent.change(input, { target: { value: text } }),
      counter,
    };
  };

  test('サーバーの失敗では再試行を置き、押すと同じ条件で 1 回読み直す', async () => {
    let failing = true;
    const { type, counter } = await renderSearch(() => (failing ? new Error('failed') : null));
    type('こたつ');
    const retry = await screen.findByRole('button', { name: '再試行' });
    expect(screen.getByText('検索できませんでした。時間をおいてやり直してください。')).toBeTruthy();
    const before = counter.searches;

    failing = false;
    fireEvent.click(retry);

    expect(await screen.findByRole('button', { name: 'さらに読み込む' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: '再試行' })).toBeNull();
    expect(counter.searches).toBe(before + 1);
  });

  test('条件の誤りでは、再試行を置かずに条件を確認するよう示す', async () => {
    const { type } = await renderSearch(
      () =>
        ({
          data: null,
          errors: [{ message: 'invalid regexp', extensions: { code: 'BAD_USER_INPUT' } }],
        }) as unknown as GraphQLResponse,
    );
    type('こたつ');

    expect(
      await screen.findByText('検索できませんでした。条件を確認してから、やり直してください。'),
    ).toBeTruthy();
    expect(screen.queryByRole('button', { name: '再試行' })).toBeNull();
  });

  test('誤った行を示す条件の誤りは、空の行を飛ばして数え、画面のその行の欄に出す。修正したら消す (#2545)', async () => {
    let failing = false;
    const { type } = await renderSearch(() =>
      failing
        ? ({
            data: null,
            errors: [
              {
                message: 'invalid conditions: keywords[1]: missing closing ]',
                extensions: {
                  code: 'BAD_USER_INPUT',
                  invalidKeywords: [{ list: 'keywords', index: 1, reason: 'missing closing ]' }],
                },
              },
            ],
          } as unknown as GraphQLResponse)
        : null,
    );
    type('こたつ');
    await screen.findByRole('button', { name: 'さらに読み込む' });
    // 2 行目は空のまま送らないので、tenban の 2 番目 (index 1) は画面の 3 行目にあたる。
    fireEvent.click(screen.getAllByRole('button', { name: 'キーワードを追加' })[0]!);
    fireEvent.click(screen.getAllByRole('button', { name: 'キーワードを追加' })[0]!);
    failing = true;
    fireEvent.change(screen.getByRole('textbox', { name: '含めるキーワード（3行目）' }), {
      target: { value: '[' },
    });

    const third = screen.getByRole('textbox', { name: '含めるキーワード（3行目）' });
    await waitFor(() => expect(third.getAttribute('aria-invalid')).toBe('true'));
    expect(describedText(third)).toContain(
      'この行のキーワードが正しくありません: missing closing ]',
    );
    expect(
      screen
        .getByRole('textbox', { name: '含めるキーワード（1行目）' })
        .getAttribute('aria-invalid'),
    ).not.toBe('true');
    expect(
      screen
        .getByRole('textbox', { name: '含めるキーワード（2行目）' })
        .getAttribute('aria-invalid'),
    ).not.toBe('true');

    failing = false;
    fireEvent.change(third, { target: { value: 'アニメ' } });

    await waitFor(() => expect(third.getAttribute('aria-invalid')).not.toBe('true'));
    expect(screen.queryByText(/この行のキーワードが正しくありません/)).toBeNull();
  });

  test('続きの読み込みの失敗は、サーバーの失敗として示し、再試行は置かない', async () => {
    let failing = false;
    const { type } = await renderSearch(() => (failing ? new Error('failed') : null));
    type('こたつ');
    const more = await screen.findByRole('button', { name: 'さらに読み込む' });

    failing = true;
    fireEvent.click(more);

    expect(
      await screen.findByText('検索できませんでした。時間をおいてやり直してください。'),
    ).toBeTruthy();
    expect(screen.queryByRole('button', { name: '再試行' })).toBeNull();
    expect(screen.getByRole('button', { name: 'さらに読み込む' })).toBeTruthy();
  });
});
