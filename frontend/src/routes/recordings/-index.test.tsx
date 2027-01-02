import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { GraphQLError } from 'graphql';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createDemoEnvironment, renderRoute } from '../../test/route';
import { createRootValue } from '../../demo/data';
import { createEventHub } from '../../demo/events';
import { RecordingCard } from '../../recordings/RecordingCard';
import { Route } from './index';

// RecordingCard は動きを変えずに、描いた回数だけを数えられるようにする。
vi.mock(import('../../recordings/RecordingCard'), async (importOriginal) => {
  const original = await importOriginal();

  return { ...original, RecordingCard: vi.fn(original.RecordingCard) };
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

type KeywordFilter = { text: string; regexp?: boolean | null };

// readable は、正規表現のキーワードがすべて読めるかを返す。
function readable(keywords: readonly KeywordFilter[] | null | undefined): boolean {
  return (keywords ?? []).every((keyword) => {
    if (keyword.regexp !== true) {
      return true;
    }
    try {
      new RegExp(keyword.text, 'u');

      return true;
    } catch {
      return false;
    }
  });
}

// recordingsRejectingBadRegexp は、本物のサーバーと同じく、読めない正規表現を BAD_USER_INPUT で拒む録画の一覧を返す。
// 読める条件では一致する録画のない一覧を返す。
function recordingsRejectingBadRegexp(args: { filter?: { keywords?: KeywordFilter[] | null } }) {
  if (!readable(args.filter?.keywords)) {
    throw new GraphQLError('error parsing regexp', { extensions: { code: 'BAD_USER_INPUT' } });
  }

  return { edges: [], pageInfo: { hasNextPage: false, endCursor: null } };
}

// filterButton は、広い画面で絞り込みのカードを開くボタン。狭い画面のボタンは開閉の状態を持たない。
const filterButton = () => screen.getByRole('button', { name: /^絞り込み/, expanded: false });

describe('RecordingsPage', () => {
  test('絞り込みは既定で畳み、ボタンで開く。畳んでも、使っている条件の数が分かる (#2980)', async () => {
    const { router } = await renderRoute(
      Route,
      '/recordings/',
      '/recordings',
      createDemoEnvironment(),
    );
    await screen.findAllByRole('button', { name: /を視聴済みにする$/ });
    expect(screen.queryByRole('button', { name: '絞り込む' })).toBeNull();

    await act(() => router.navigate({ to: '/recordings', search: { from: '2020-01-01' } }));
    expect(filterButton().getAttribute('aria-label')).toBe('絞り込み（1 件の条件）');

    fireEvent.click(filterButton());
    expect(screen.getByRole('button', { name: '絞り込む' })).toBeTruthy();
  });

  test('一覧を、絞り込みのフォームのデータを待たずに読み始める', async () => {
    const listed: unknown[] = [];
    const environment = createDemoEnvironment(
      {},
      {
        hold: ({ name }, variables) => {
          if (name === 'recordingsListQuery') {
            listed.push(variables);
          }

          return name === 'recordingsTagsQuery';
        },
      },
    );
    await renderRoute(Route, '/recordings/', '/recordings', environment);
    await waitFor(() => expect(listed).toHaveLength(1));
    // フォームのデータが来ないうちは、一覧だけを出さない。
    expect(document.querySelector('[data-recording-id]')).toBeNull();
  });

  test('読めない正規表現で探しても、絞り込みのフォームを残し、修正して探し直せる (#2391)', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const environment = createDemoEnvironment({ recordings: recordingsRejectingBadRegexp });
    const { router } = await renderRoute(Route, '/recordings/', '/recordings', environment);
    await act(() =>
      router.navigate({
        to: '/recordings',
        search: {
          keywords: [{ text: '(', regexp: true, caseSensitive: false, fields: ['NAME'] }],
        },
      }),
    );

    expect(await screen.findByText(/検索の条件を受け付けられませんでした/)).toBeTruthy();
    fireEvent.click(filterButton());
    const input = screen.getByDisplayValue('(');

    fireEvent.change(input, { target: { value: 'ニュース' } });
    fireEvent.click(screen.getByRole('button', { name: '絞り込む' }));

    expect(await screen.findByText('条件に一致する番組は見つかりませんでした')).toBeTruthy();
    expect(screen.queryByText(/検索の条件を受け付けられませんでした/)).toBeNull();
  });

  test('拒まれた語と理由を、一覧の代わりに出す', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const environment = createDemoEnvironment({
      recordings: () => {
        throw new GraphQLError('invalid conditions', {
          extensions: {
            code: 'BAD_USER_INPUT',
            invalidKeywords: [
              { list: 'keywords', index: 1, reason: 'too large' },
              { list: 'captionKeywords', index: 0, reason: 'missing closing )' },
            ],
          },
        });
      },
    });
    const { router } = await renderRoute(Route, '/recordings/', '/recordings', environment);
    const row = (text: string) => ({ text, regexp: true, caseSensitive: false });
    await act(() =>
      router.navigate({
        to: '/recordings',
        search: {
          keywords: [
            { ...row('こたつ'), fields: ['NAME'] },
            { ...row('.{0,1000}'), fields: ['NAME'] },
          ],
          captionKeywords: [row('(')],
        },
      }),
    );

    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('.{0,1000} が正しくありません: too large');
    expect(alert.textContent).toContain('( が正しくありません: missing closing )');
  });

  test('カードのボタンで視聴済みを切り替え、視聴済みの録画にマークを出す (#2183)', async () => {
    await renderRoute(Route, '/recordings/', '/recordings', createDemoEnvironment());
    const unmark = { name: /の視聴済みを取り消す$/ };
    const before = (await screen.findAllByRole('button', unmark)).length;
    expect(screen.getAllByText('視聴済み')).toHaveLength(before);

    fireEvent.click(screen.getAllByRole('button', { name: /を視聴済みにする$/ })[0]!);
    await waitFor(() => expect(screen.getAllByRole('button', unmark)).toHaveLength(before + 1));
    expect(screen.getAllByText('視聴済み')).toHaveLength(before + 1);

    fireEvent.click(screen.getAllByRole('button', unmark)[0]!);
    await waitFor(() => expect(screen.getAllByRole('button', unmark)).toHaveLength(before));
    expect(screen.getAllByText('視聴済み')).toHaveLength(before);
  });

  test('続きの読み込みで足した録画も、ボタンで視聴済みを切り替えられる (#2183)', async () => {
    // デモの録画は 1 ページに収まるので、6 件ずつ返させる。視聴済みの録画は、録画中と 4K の録画を含めて、新しい方から 6 件以内にある。
    const now = Date.now();
    const demo = createRootValue(createEventHub(), now) as {
      recordings: (args: Record<string, unknown>) => unknown;
    };
    const paged = (args: Record<string, unknown>) => demo.recordings({ ...args, first: 6 });
    const environment = createDemoEnvironment({ recordings: paged }, { now });
    await renderRoute(Route, '/recordings/', '/recordings', environment);
    const mark = { name: /を視聴済みにする$/ };
    const unmark = { name: /の視聴済みを取り消す$/ };
    const firstPage = (await screen.findAllByRole('button', mark)).length;
    const before = screen.getAllByRole('button', unmark).length;

    fireEvent.click(screen.getByRole('button', { name: 'さらに読み込む' }));
    await waitFor(() =>
      expect(screen.getAllByRole('button', mark).length).toBeGreaterThan(firstPage),
    );
    fireEvent.click(screen.getAllByRole('button', mark).at(-1)!);
    await waitFor(() => expect(screen.getAllByRole('button', unmark)).toHaveLength(before + 1));

    fireEvent.click(screen.getAllByRole('button', unmark).at(-1)!);
    await waitFor(() => expect(screen.getAllByRole('button', unmark)).toHaveLength(before));
  });

  test('絞り込みを変えて読み直す間も、前の一覧を出したままにする', async () => {
    const demo = createRootValue(createEventHub(), Date.now()) as {
      recordings: (args: Record<string, unknown>) => unknown;
    };
    let release: () => void = () => {};
    const environment = createDemoEnvironment({
      recordings: async (args: { filter?: { states?: string[] } | null }) => {
        if (args.filter?.states !== undefined) {
          await new Promise<void>((resolve) => {
            release = resolve;
          });
        }

        return demo.recordings(args);
      },
    });
    const { router } = await renderRoute(Route, '/recordings/', '/recordings', environment);
    const cards = () => document.querySelectorAll('[data-recording-id]').length;
    await waitFor(() => expect(cards()).toBeGreaterThan(0));
    const before = cards();

    await act(async () => router.navigate({ to: '/recordings', search: { states: ['FAILED'] } }));
    expect(cards()).toBe(before);

    await act(async () => release());
    await waitFor(() => expect(cards()).toBeLessThan(before));
  });

  test('続きを読み込む間に視聴済みにした続きの録画は、読み込んだ後も視聴済みのまま出す', async () => {
    const now = Date.now();
    const demo = createRootValue(createEventHub(), now) as {
      recordings: (args: Record<string, unknown>) => unknown;
    };
    // 3 件ずつ返し、3 ページ目は release を呼ぶまで待たせる。
    let release = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    const loads: unknown[] = [];
    const paged = async (args: Record<string, unknown>) => {
      if (args.after != null) {
        loads.push(args.after);
        if (loads.length === 2) {
          await held;
        }
      }

      return demo.recordings({ ...args, first: 3 });
    };
    const environment = createDemoEnvironment({ recordings: paged }, { now });
    await renderRoute(Route, '/recordings/', '/recordings', environment);
    const toggles = { name: /(を視聴済みにする|の視聴済みを取り消す)$/ };
    const count = () => document.querySelectorAll('[data-recording-id]').length;
    await screen.findAllByRole('button', toggles);
    const firstPage = count();
    fireEvent.click(screen.getByRole('button', { name: 'さらに読み込む' }));
    await waitFor(() => expect(count()).toBeGreaterThan(firstPage));
    const secondPage = count();

    fireEvent.click(screen.getByRole('button', { name: 'さらに読み込む' }));
    await waitFor(() => expect(loads).toHaveLength(2));
    // 2 ページ目の最後の録画の視聴済みを切り替える。
    const last = () => screen.getAllByRole('button', toggles)[shownToggles - 1]!;
    const shownToggles = screen.getAllByRole('button', toggles).length;
    const before = last().getAttribute('aria-label');
    fireEvent.click(last());
    await waitFor(() => expect(last().getAttribute('aria-label')).not.toBe(before));
    const switched = last().getAttribute('aria-label');

    await act(async () => release());
    await waitFor(() => expect(count()).toBeGreaterThan(secondPage));
    expect(last().getAttribute('aria-label')).toBe(switched);
  });

  test('録画を選んだり外したりしても、一覧のカードを描き直さない', async () => {
    await renderRoute(Route, '/recordings/', '/recordings', createDemoEnvironment());
    fireEvent.click(await screen.findByRole('button', { name: '選択' }));
    const boxes = await screen.findAllByRole('checkbox');
    expect(boxes.length).toBeGreaterThan(1);
    const box = boxes.find((element) => element.getAttribute('aria-disabled') === 'false')!;
    vi.mocked(RecordingCard).mockClear();
    const drawn = () => vi.mocked(RecordingCard).mock.calls.map(([{ recording }]) => recording.id);

    fireEvent.click(box);
    expect(box.getAttribute('aria-checked')).toBe('true');
    expect(screen.getByRole('button', { name: '選択した1件を削除' })).toBeTruthy();
    expect(drawn()).toEqual([]);

    fireEvent.click(box);
    expect(box.getAttribute('aria-checked')).toBe('false');
    expect(drawn()).toEqual([]);
  });

  test('まとめての削除に失敗したら、読み込みではなく、削除の失敗として伝える', async () => {
    const environment = createDemoEnvironment({
      deleteRecordings: () => {
        throw new Error('failed');
      },
    });
    await renderRoute(Route, '/recordings/', '/recordings', environment);
    fireEvent.click(await screen.findByRole('button', { name: '選択' }));
    const box = await waitFor(() => {
      const found = document.querySelector<HTMLElement>(
        '[data-watched-card] [role=checkbox][aria-disabled=false]',
      );
      expect(found).not.toBeNull();

      return found!;
    });
    fireEvent.click(box);
    fireEvent.click(await screen.findByRole('button', { name: '選択した1件を削除' }));
    const dialog = await screen.findByRole('dialog');
    fireEvent.click(within(dialog).getByRole('button', { name: '削除' }));

    expect((await screen.findByRole('alert')).textContent).toContain('削除できませんでした');
  });

  test('まとめての削除が成功した後、次の削除が失敗したら、前の成功の表示を消す', async () => {
    let calls = 0;
    const environment = createDemoEnvironment((root) => ({
      deleteRecordings: (args: { ids: string[] }) => {
        if (++calls > 1) {
          throw new Error('failed');
        }

        return (root.deleteRecordings as (args: { ids: string[] }) => unknown)(args);
      },
    }));
    await renderRoute(Route, '/recordings/', '/recordings', environment);
    const removeFirst = async () => {
      fireEvent.click(await screen.findByRole('button', { name: '選択' }));
      // デモの録画は時刻で変わるので、番組名ではなく、選べる最初の録画を選ぶ。
      const box = await waitFor(() => {
        const found = document.querySelector<HTMLElement>(
          '[data-watched-card] [role=checkbox][aria-disabled=false]',
        );
        expect(found).not.toBeNull();

        return found!;
      });
      fireEvent.click(box);
      fireEvent.click(screen.getByRole('button', { name: '選択した1件を削除' }));
      const dialog = await screen.findByRole('dialog', { name: '録画の削除' });
      await act(async () => fireEvent.click(within(dialog).getByRole('button', { name: '削除' })));
    };
    await removeFirst();
    await screen.findByText('1件の録画を削除しました');

    await removeFirst();
    await screen.findByText('削除できませんでした。時間をおいてやり直してください。');
    expect(screen.queryByText('1件の録画を削除しました')).toBeNull();
  });
});
