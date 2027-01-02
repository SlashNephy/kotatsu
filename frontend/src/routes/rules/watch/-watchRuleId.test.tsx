import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import { GraphQLError } from 'graphql';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createDemoEnvironment, createFailingEnvironment, renderRoute } from '../../../test/route';
import { Route } from './$watchRuleId';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

// rejectBadKeywords は、本物のサーバーと同じく、語が「(」の行を、送った行の中の位置と理由を付けて拒むプレビューを返す。
function rejectBadKeywords(args: { input: { conditions: { keywords: { text: string }[] } } }) {
  const invalidKeywords = args.input.conditions.keywords.flatMap(({ text }, index) =>
    text === '(' ? [{ list: 'keywords', index, reason: 'missing closing )' }] : [],
  );
  if (invalidKeywords.length > 0) {
    throw new GraphQLError('invalid conditions', {
      extensions: { code: 'BAD_USER_INPUT', invalidKeywords },
    });
  }

  return { edges: [], pageInfo: { hasNextPage: false, endCursor: null } };
}

describe('WatchRulePage', () => {
  test('エラーの後に別の視聴ルールへ移ると、エラーの表示を消して読み直す (#1453)', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    // 1 つ目は読み込みに失敗する。2 つ目は、応答を返さず読み込み中のままにする。
    const { environment, requested } = createFailingEnvironment('WatchRule:1');
    const { router } = await renderRoute(
      Route,
      '/rules/watch/$watchRuleId',
      '/rules/watch/WatchRule:1',
      environment,
    );
    expect(
      await screen.findByText('読み込めませんでした。時間をおいてやり直してください。'),
    ).toBeTruthy();

    await act(() =>
      router.navigate({ to: '/rules/watch/$watchRuleId', params: { watchRuleId: 'WatchRule:2' } }),
    );

    expect(screen.queryByText('読み込めませんでした。時間をおいてやり直してください。')).toBeNull();
    expect(requested.some((variables) => variables.includes('WatchRule:2'))).toBe(true);
  });

  test('誤ったキーワードの行の下に理由を出し、修正したら消す', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const environment = createDemoEnvironment({ previewRule: rejectBadKeywords });
    await renderRoute(Route, '/rules/watch/$watchRuleId', '/rules/watch/new', environment);
    const add = (await screen.findAllByRole('button', { name: 'キーワードを追加' }))[0]!;
    const row = (index: number) =>
      screen.getByRole('textbox', { name: `含めるキーワード（${index}行目）` });
    while (screen.queryByRole('textbox', { name: '含めるキーワード（3行目）' }) === null) {
      fireEvent.click(add);
    }
    fireEvent.change(row(1), { target: { value: 'こたつ' } });

    // 空の 2 行目は送らないので、tenban の 2 番目の行は、画面の 3 行目にあたる。
    fireEvent.change(row(3), { target: { value: '(' } });
    expect(
      await screen.findByText('この行のキーワードが正しくありません: missing closing )'),
    ).toBeTruthy();
    expect([1, 2, 3].filter((i) => row(i).getAttribute('aria-invalid') === 'true')).toEqual([3]);

    fireEvent.change(row(3), { target: { value: 'みかん' } });
    expect(screen.queryByText(/この行のキーワードが正しくありません/)).toBeNull();
  });
});
