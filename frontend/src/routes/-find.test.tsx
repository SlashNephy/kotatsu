import { cleanup, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createDemoEnvironment, renderRoute } from '../test/route';
import { Route } from './find';

afterEach(() => {
  cleanup();
});

describe('FindPage', () => {
  test('語で、番組、録画、予約、ルールをまとめて探し、種類ごとに一覧へのリンクを付ける', async () => {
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
      (screen.getByRole('textbox', { name: '番組、録画、予約、ルールを探す' }) as HTMLInputElement)
        .value,
    ).toBe('こたつ探偵');
  });

  test('一致するものがなければ、そう示す', async () => {
    await renderRoute(Route, '/find', '/find?q=zzzzzz', createDemoEnvironment());

    expect(await screen.findByText('一致するものはありません')).toBeTruthy();
  });

  test('語がなければ、探さずに使い方を示す', async () => {
    await renderRoute(Route, '/find', '/find', createDemoEnvironment());

    expect(
      await screen.findByText('探す語を入れると、番組、録画、予約、ルールをまとめて探します'),
    ).toBeTruthy();
  });
});
