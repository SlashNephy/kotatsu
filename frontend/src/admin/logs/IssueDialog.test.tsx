import { MantineProvider } from '@mantine/core';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import '../../i18n';
import { IssueDialog } from './IssueDialog';

const fields = { title: '題', version: 'v1', environment: '環境', logs: 'ログ' };

// setClipboard は、ブラウザのクリップボードを替える。undefined は HTTP で開いて使えないとき。
function setClipboard(clipboard: { writeText: () => Promise<void> } | undefined) {
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: clipboard });
}

function renderDialog() {
  render(
    <MantineProvider env="test">
      <IssueDialog initial={fields} full={fields} onClose={() => {}} />
    </MantineProvider>,
  );
}

const clickCopy = () => fireEvent.click(screen.getByRole('button', { name: /^コピー/ }));

afterEach(() => {
  cleanup();
  Reflect.deleteProperty(navigator, 'clipboard');
});

describe('IssueDialog', () => {
  test.each([
    ['HTTP で開いていて、クリップボードがない', undefined],
    ['ブラウザに拒否された', { writeText: () => Promise.reject(new Error('denied')) }],
  ])('コピーできなければ、画面に示す: %s', async (_name, clipboard) => {
    setClipboard(clipboard);
    renderDialog();

    clickCopy();
    expect((await screen.findByRole('alert')).textContent).toContain('コピーできませんでした');
    expect(screen.queryByRole('button', { name: 'コピーしました' })).toBeNull();
  });

  test('失敗の後にコピーできたら、失敗の表示を消す', async () => {
    const writeText = vi
      .fn<() => Promise<void>>()
      .mockRejectedValueOnce(new Error('denied'))
      .mockResolvedValueOnce();
    setClipboard({ writeText });
    renderDialog();

    clickCopy();
    await screen.findByRole('alert');
    clickCopy();
    await screen.findByRole('button', { name: 'コピーしました' });
    expect(screen.queryByRole('alert')).toBeNull();
  });
});
