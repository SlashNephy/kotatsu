import { MantineProvider } from '@mantine/core';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import '../i18n';
import { CopyField } from './CopyField';

// setClipboard は、ブラウザのクリップボードを替える。
function setClipboard(writeText: (value: string) => Promise<void>) {
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
}

const field = (value: string) => (
  <MantineProvider env="test">
    <CopyField value={value} copyLabel="コピー" copiedLabel="コピーしました" />
  </MantineProvider>
);

const clickCopy = () => fireEvent.click(screen.getByRole('button', { name: 'コピー' }));

afterEach(() => {
  cleanup();
  Reflect.deleteProperty(navigator, 'clipboard');
});

describe('CopyField', () => {
  test('コピーできたら、ボタンの文字を変え、失敗は示さない', async () => {
    const writeText = vi.fn<(value: string) => Promise<void>>().mockResolvedValue();
    setClipboard(writeText);
    render(field('値'));

    clickCopy();
    await screen.findByRole('button', { name: 'コピーしました' });
    expect(writeText).toHaveBeenCalledWith('値');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  test('クリップボードがなければ、失敗を示す', async () => {
    render(field('値'));

    clickCopy();
    await screen.findByRole('alert');
    expect(screen.queryByRole('button', { name: 'コピーしました' })).toBeNull();
  });

  test('拒否された後にコピーできたら、失敗の表示を消す', async () => {
    setClipboard(
      vi
        .fn<(value: string) => Promise<void>>()
        .mockRejectedValueOnce(new Error('denied'))
        .mockResolvedValueOnce(),
    );
    render(field('値'));

    clickCopy();
    await screen.findByRole('alert');
    clickCopy();
    await screen.findByRole('button', { name: 'コピーしました' });
    expect(screen.queryByRole('alert')).toBeNull();
  });

  test('値を画面に出していない所では、コピーできなかったときに値も出す', async () => {
    render(
      <MantineProvider env="test">
        <CopyField value="値" copyLabel="コピー" copiedLabel="コピーしました" showValueOnFailure />
      </MantineProvider>,
    );
    expect(screen.queryByText('値')).toBeNull();

    clickCopy();
    expect(await screen.findByText('値')).toBeTruthy();
  });

  test('値が変わったら、前の値の失敗を残さない', async () => {
    const { rerender } = render(field('前の値'));

    clickCopy();
    await screen.findByRole('alert');
    rerender(field('次の値'));
    expect(screen.queryByRole('alert')).toBeNull();
  });
});
