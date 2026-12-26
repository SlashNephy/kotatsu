import { act, cleanup, fireEvent, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import type { DemoRoot } from '../demo';
import { createDemoEnvironment, renderWithRouter } from '../test/route';
import { addRule, libraryHit, withLibraryFiles } from '../test/siteSearch';
import { HeaderSearch } from './HeaderSearch';

afterEach(() => {
  cleanup();
});

// open は、虫眼鏡を押して、text を打つ。
async function open(text: string) {
  const rendered = await renderWithRouter(<HeaderSearch />, createDemoEnvironment());
  fireEvent.click(screen.getByRole('button', { name: '検索' }));
  const input = await screen.findByRole('textbox', {
    name: '番組、録画、ライブラリ、予約、ルールを探す',
  });
  fireEvent.change(input, { target: { value: text } });

  return { ...rendered, input };
}

describe('HeaderSearch (#1627)', () => {
  test('打つと、番組、録画、ライブラリ、予約、ルールを同じ語で探し、種類ごとにポップオーバーに出す', async () => {
    await open('こたつ探偵');

    const rules = await screen.findByRole('region', { name: '録画のルール' }, { timeout: 3000 });
    expect(within(rules).getByRole('link', { name: /^こたつ探偵/ })).toBeTruthy();
    expect(screen.getByRole('region', { name: '番組' })).toBeTruthy();
    // すべての結果は、検索の結果の画面で見る。
    expect(
      screen.getByRole('link', { name: '「こたつ探偵」のすべての結果を見る' }).getAttribute('href'),
    ).toBe('/find?q=%E3%81%93%E3%81%9F%E3%81%A4%E6%8E%A2%E5%81%B5');
  });

  test('ライブラリを探し終えるのを待たずに、ほかの種類の結果を出す (#2802)', async () => {
    const environment = createDemoEnvironment(
      withLibraryFiles({ hits: [libraryHit('archive', 'こたつ探偵 第1話.ts')] }),
      { hold: (request) => request.name === 'SiteSearchLibraryFilesQuery' },
    );
    await renderWithRouter(<HeaderSearch />, environment);
    fireEvent.click(screen.getByRole('button', { name: '検索' }));
    fireEvent.change(await screen.findByRole('textbox'), { target: { value: 'こたつ探偵' } });

    expect(
      await screen.findByRole('region', { name: '録画のルール' }, { timeout: 3000 }),
    ).toBeTruthy();
    expect(
      within(screen.getByRole('region', { name: 'ライブラリ' })).getByText('探しています…'),
    ).toBeTruthy();
  });

  test('打ち直したら、新しい語でライブラリを探し終える前に、ほかの種類の結果を替える (#2802)', async () => {
    const environment = createDemoEnvironment(
      withLibraryFiles({ hits: [libraryHit('archive', 'こたつ探偵 第1話.ts')] }),
      {
        hold: (request, variables) =>
          request.name === 'SiteSearchLibraryFilesQuery' && variables['query'] === 'zzzzzz',
      },
    );
    await renderWithRouter(<HeaderSearch />, environment);
    fireEvent.click(screen.getByRole('button', { name: '検索' }));
    fireEvent.change(await screen.findByRole('textbox'), { target: { value: 'こたつ探偵' } });
    await screen.findByRole('link', { name: /第1話/ }, { timeout: 3000 });

    fireEvent.change(screen.getByRole('textbox'), { target: { value: 'zzzzzz' } });
    expect(await screen.findByText('探しています…', {}, { timeout: 3000 })).toBeTruthy();
    expect(screen.queryByRole('region', { name: '録画のルール' })).toBeNull();
  });

  test('保存先プールのほかにライブラリがなければ、ライブラリを探さない (#2802)', async () => {
    const sent: string[] = [];
    const environment = createDemoEnvironment(
      { libraries: () => [{ name: 'main', kind: 'POOL' }] },
      {
        hold: (request) => {
          sent.push(request.name);

          return false;
        },
      },
    );
    await renderWithRouter(<HeaderSearch />, environment);
    fireEvent.click(screen.getByRole('button', { name: '検索' }));
    fireEvent.change(await screen.findByRole('textbox'), { target: { value: 'こたつ探偵' } });

    expect(
      await screen.findByRole('region', { name: '録画のルール' }, { timeout: 3000 }),
    ).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'ライブラリ' })).toBeNull();
    expect(sent).toContain('HeaderSearchQuery');
    expect(sent).not.toContain('SiteSearchLibraryFilesQuery');
  });

  test('同じ語で探し直したら、前の結果を出したまま再取得し、増えたルールを足す', async () => {
    let demo: DemoRoot = {};
    let sent = 0;
    let held = false;
    const environment = createDemoEnvironment(
      (root) => {
        demo = root;

        return {};
      },
      {
        hold: (request) => {
          if (request.name !== 'HeaderSearchQuery') {
            return false;
          }
          sent += 1;

          return held;
        },
      },
    );
    await renderWithRouter(<HeaderSearch />, environment);
    const search = async () => {
      fireEvent.click(screen.getByRole('button', { name: '検索' }));
      const input = await screen.findByRole('textbox');
      // 続けて打った途中の語では探さない。
      fireEvent.change(input, { target: { value: 'こた' } });
      fireEvent.change(input, { target: { value: 'こたつ探偵' } });

      return screen.findByRole('region', { name: '録画のルール' }, { timeout: 3000 });
    };
    const close = () => fireEvent.click(screen.getByRole('button', { name: '検索', hidden: true }));
    await search();
    expect(sent).toBe(1);
    close();
    addRule(demo, 'こたつ探偵の再放送');

    await search();
    expect(sent).toBe(2);
    expect(await screen.findByRole('link', { name: /^こたつ探偵の再放送/ })).toBeTruthy();
    close();

    // 応答を待つ間は読み込み中に戻さず、前の結果を出す。
    held = true;
    const rules = await search();
    expect(sent).toBe(3);
    expect(within(rules).getByRole('link', { name: /^こたつ探偵の再放送/ })).toBeTruthy();
    expect(screen.queryByText('探しています…')).toBeNull();
  });

  test('日本語入力で変換している間は探さず、確定してから探す', async () => {
    await renderWithRouter(<HeaderSearch />, createDemoEnvironment());
    fireEvent.click(screen.getByRole('button', { name: '検索' }));
    const input = await screen.findByRole('textbox', {
      name: '番組、録画、ライブラリ、予約、ルールを探す',
    });
    fireEvent.compositionStart(input);
    fireEvent.change(input, { target: { value: 'こたつ探偵' } });
    // 入力が止まってから探すまでの時間を過ぎても、変換している間は探さない。
    await act(() => new Promise((resolve) => setTimeout(resolve, 600)));
    expect(screen.queryByRole('region')).toBeNull();

    fireEvent.compositionEnd(input);
    expect(
      await screen.findByRole('region', { name: '録画のルール' }, { timeout: 3000 }),
    ).toBeTruthy();
  });

  test('結果を押したら、その画面へ移り、ポップオーバーを閉じる', async () => {
    const { router } = await open('こたつ探偵');

    const rules = await screen.findByRole('region', { name: '録画のルール' }, { timeout: 3000 });
    await act(async () => {
      fireEvent.click(within(rules).getByRole('link', { name: /^こたつ探偵/ }));
    });

    expect(router.state.location.pathname).toMatch(/^\/rules\/.+/);
    expect(
      screen.queryByRole('textbox', { name: '番組、録画、ライブラリ、予約、ルールを探す' }),
    ).toBeNull();
  });

  test('Enter で、打った言葉をすべて探す検索の結果の画面へ移る', async () => {
    const { router, input } = await open('  ニュース  ');
    await act(async () => {
      fireEvent.submit(input);
    });

    expect(router.state.location.pathname).toBe('/find');
    expect(router.state.location.search).toEqual({ q: 'ニュース' });
    // 移ったら、入力欄を閉じる。
    expect(
      screen.queryByRole('textbox', { name: '番組、録画、ライブラリ、予約、ルールを探す' }),
    ).toBeNull();
  });

  test('何も打たずに Enter を押したら、条件を入れずに番組検索の画面を開く', async () => {
    const { router, input } = await open(' ');
    await act(async () => {
      fireEvent.submit(input);
    });

    expect(router.state.location.pathname).toBe('/search');
    expect(router.state.location.search).toEqual({});
  });
});
