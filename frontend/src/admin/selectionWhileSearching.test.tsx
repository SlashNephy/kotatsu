import { MantineProvider } from '@mantine/core';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { RelayEnvironmentProvider } from 'react-relay';
import type { GraphQLResponse } from 'relay-runtime';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment } from '../test/route';
import { MissingRecordings } from './MissingRecordings';
import { RecordingRenames } from './RecordingRenames';

afterEach(cleanup);

// screens は、探した録画を初めからすべて選ぶ画面。どちらも、選んだ録画を確認してからまとめて処理する。
const screens = [
  {
    name: 'ファイルの見つからない録画',
    Component: MissingRecordings,
    mutation: 'MissingRecordingsCleanUpMutation',
    search: '録画を検索',
    run: /をDBから削除$/,
    confirm: '削除',
    found: (ids: string[]) => ({
      missingRecordings: ids.map((id) => ({
        recording: {
          id,
          name: `録画${id}`,
          recordedFrom: '2026-11-01T21:00:00+09:00',
          protected: false,
        },
        segments: 1,
        missingSegments: 1,
      })),
    }),
    done: { cleanUpMissingRecordings: { deletedRecordings: 1, prunedSegments: 0, skipped: 0 } },
  },
  {
    name: 'ファイル名の付け直し',
    Component: RecordingRenames,
    mutation: 'RecordingRenamesMutation',
    search: '変更する録画を検索',
    run: /件の名前を変更$/,
    confirm: '名前を変更',
    found: (ids: string[]) => ({
      recordingRenames: ids.map((id) => ({
        recording: { id, name: `録画${id}` },
        files: [{ from: `${id}.m2ts`, to: `2026/${id}.m2ts` }],
      })),
    }),
    done: { renameRecordingFiles: { renamed: 1, skipped: 0, failed: 0 } },
  },
];

type Screen = (typeof screens)[number];

// open は、画面を出し、録画 A と B を見つけた状態にする。その後の応答は、answer を呼ぶまで返さない。
async function open({ Component, mutation, search, run, confirm, found, done }: Screen) {
  const sent: unknown[] = [];
  const waiting: ((response: GraphQLResponse | Error) => void)[] = [];
  const environment = createTestEnvironment((request, variables) => {
    if (request.name === mutation) {
      sent.push(variables['ids']);
    }

    return new Promise((resolve) => waiting.push(resolve));
  });
  render(
    <MantineProvider env="test">
      <RelayEnvironmentProvider environment={environment}>
        <Component />
      </RelayEnvironmentProvider>
    </MantineProvider>,
  );
  const answer = (response: GraphQLResponse | Error) =>
    act(async () => {
      expect(waiting).toHaveLength(1);
      waiting.shift()?.(response);
    });
  const click = (element: HTMLElement) => act(async () => fireEvent.click(element));
  // hidden は、確認のダイアログの後ろにあるボタンも探すため。
  const button = (name: string | RegExp) =>
    screen.getByRole<HTMLButtonElement>('button', { name, hidden: true });
  const page = {
    sent,
    waiting,
    answerFound: (...ids: string[]) => answer({ data: found(ids) } as GraphQLResponse),
    answerDone: () => answer({ data: done } as GraphQLResponse),
    answerError: () => answer(new Error('failed')),
    search: () => click(button(search)),
    searchButton: () => button(search),
    runButton: () => button(run),
    confirm: async () => {
      await click(button(run));
      await click(within(screen.getByRole('dialog')).getByRole('button', { name: confirm }));
    },
    toggle: (id: string) => click(screen.getByRole('checkbox', { name: `録画${id} を選択` })),
    checkboxes: () =>
      screen
        .getAllByRole<HTMLInputElement>('checkbox', { hidden: true })
        .map(({ checked, disabled }) => ({ checked, disabled })),
  };
  await page.search();
  await page.answerFound('A', 'B');

  return page;
}

describe.each(screens)('$name の選択', (target) => {
  test('探し直している間は、選択と実行を止め、終わったら戻す', async () => {
    const page = await open(target);

    await page.search();
    expect(page.checkboxes().every(({ disabled }) => disabled)).toBe(true);
    expect(page.runButton().disabled).toBe(true);

    await page.answerFound('A', 'B');
    expect(page.checkboxes().some(({ disabled }) => disabled)).toBe(false);
    expect(page.runButton().disabled).toBe(false);
  });

  test('探し直しを始めたら、確認のダイアログを閉じる', async () => {
    const page = await open(target);
    await act(async () => fireEvent.click(page.runButton()));
    expect(screen.getByRole('dialog')).toBeDefined();

    await page.search();

    expect(screen.queryByRole('dialog')).toBeNull();
  });

  test('探し直しても、外した録画は外したままにし、新しく見つかった録画は選ぶ', async () => {
    const page = await open(target);
    await page.toggle('B');

    await page.search();
    await page.answerFound('A', 'B', 'C');

    expect(page.checkboxes().map(({ checked }) => checked)).toEqual([true, false, true]);
  });

  test('実行している間と、その後に自動で探し直している間も、選択と実行を止める', async () => {
    const page = await open(target);
    await page.toggle('B');

    await page.confirm();
    expect(page.sent).toEqual([['A']]);
    expect(page.checkboxes().every(({ disabled }) => disabled)).toBe(true);
    expect(page.runButton().disabled).toBe(true);
    expect(page.searchButton().disabled).toBe(true);

    await page.answerDone();
    expect(page.waiting).toHaveLength(1);
    expect(page.checkboxes().every(({ disabled }) => disabled)).toBe(true);
    expect(page.runButton().disabled).toBe(true);

    // 外した録画だけが残る。もう一度実行しても対象にならないよう、選び直さない。
    await page.answerFound('B');
    expect(page.checkboxes()).toEqual([{ checked: false, disabled: false }]);
    expect(page.runButton().disabled).toBe(true);
  });

  test('探し直しに失敗したら、前の一覧と選択のまま操作できる', async () => {
    const page = await open(target);
    await page.toggle('B');

    await page.search();
    await page.answerError();

    expect(screen.getByRole('alert').textContent).toContain('探せませんでした');
    expect(page.checkboxes()).toEqual([
      { checked: true, disabled: false },
      { checked: false, disabled: false },
    ]);
    await page.confirm();
    expect(page.sent).toEqual([['A']]);
  });

  test('実行にも、その後の探し直しにも失敗したら、選択を残してやり直せる', async () => {
    const page = await open(target);
    await page.toggle('B');

    await page.confirm();
    await page.answerError();
    await page.answerError();

    expect(page.searchButton().disabled).toBe(false);
    await page.confirm();
    expect(page.sent).toEqual([['A'], ['A']]);
  });
});
