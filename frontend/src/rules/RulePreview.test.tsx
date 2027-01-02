import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import { useState } from 'react';
import { Environment, Network, RecordSource, Store, type GraphQLResponse } from 'relay-runtime';
import { afterEach, describe, expect, test } from 'vitest';

import { emptyConditions, emptyKeyword } from '../conditions/form';
import { documentText } from '../demo/documents';
import { createRootValue } from '../demo/data';
import { createEventHub } from '../demo/events';
import { createExecutor } from '../demo/executor';
import { renderWithRouter } from '../test/route';
import { emptyRuleForm, toInput } from './form';
import { RulePreview } from './RulePreview';

afterEach(() => {
  cleanup();
});

// inputOf は、番組名のキーワード text だけのルールの入力。
function inputOf(text: string) {
  return toInput(emptyRuleForm({ ...emptyConditions(), keywords: [{ ...emptyKeyword(), text }] }));
}

// waitPreview は、入力が止まってからプレビューを取るまでの時間 (400ms) を待つ。
const waitPreview = () => act(() => new Promise((resolve) => setTimeout(resolve, 600)));

// Harness は、プレビューと、キーワードを「失敗」に変えるボタンを置く。
function Harness({ initial }: { initial: string }) {
  const [text, setText] = useState(initial);

  return (
    <>
      <button type="button" onClick={() => setText('失敗')}>
        失敗に変える
      </button>
      <button type="button" onClick={() => setText(initial)}>
        初めに戻す
      </button>
      <RulePreview input={inputOf(text)} enabled />
    </>
  );
}

describe('条件を変えた後のプレビューの失敗 (#2554)', () => {
  // renderFailing は、キーワードに「失敗」を含むプレビューだけを失敗させる、デモの環境でプレビューを描く。
  // failAfter を渡すと、その回数より後のプレビューを、入力によらず失敗させる。
  const renderFailing = async (text: string, failAfter = Infinity) => {
    const executor = createExecutor(createRootValue(createEventHub(), Date.now()));
    let previews = 0;
    const environment = new Environment({
      network: Network.create(async (request, variables) => {
        if (
          request.name === 'RulePreviewQuery' &&
          (++previews > failAfter || JSON.stringify(variables).includes('失敗'))
        ) {
          throw new Error('failed');
        }

        return (await executor.execute(documentText(request), variables)) as GraphQLResponse;
      }),
      store: new Store(new RecordSource()),
    });

    await renderWithRouter(<Harness initial={text} />, environment);

    return {
      // change は、キーワードを「失敗」に変える。
      change: () => fireEvent.click(screen.getByRole('button', { name: '失敗に変える' })),
      // back は、キーワードを初めの語に戻す。
      back: () => fireEvent.click(screen.getByRole('button', { name: '初めに戻す' })),
    };
  };

  test('前の条件に一致した番組が残るときは、前の条件の結果だと示す', async () => {
    const { change } = await renderFailing('こたつ');
    await waitPreview();
    expect(screen.getByTestId('rule-preview')).toBeTruthy();

    change();
    await waitPreview();

    expect(screen.getByRole('alert').textContent).toBe(
      'プレビューを取得できませんでした。時間をおいてやり直してください。',
    );
    expect(
      screen.getByText('前の条件に一致した番組です。今の条件では求められませんでした'),
    ).toBeTruthy();
  });

  test('前の条件の 0 件の表示を、今の条件の失敗と一緒に出さない', async () => {
    const { change } = await renderFailing('見つからない語');
    await waitPreview();
    expect(screen.getByText('一致する番組はありません')).toBeTruthy();

    change();
    await waitPreview();

    expect(screen.getByRole('alert')).toBeTruthy();
    expect(screen.queryByText('一致する番組はありません')).toBeNull();
  });

  test('同じ入力の読み直しが失敗したら、0 件の表示を失敗と一緒に出さない', async () => {
    // 1 回目 (見つからない語) は求め、2 回目 (失敗) と 3 回目 (戻した見つからない語) は失敗させる。
    const { change, back } = await renderFailing('見つからない語', 1);
    await waitPreview();
    expect(screen.getByText('一致する番組はありません')).toBeTruthy();
    change();
    await waitPreview();

    back();
    await waitPreview();

    expect(screen.getByRole('alert')).toBeTruthy();
    expect(screen.queryByText('一致する番組はありません')).toBeNull();
  });
});
