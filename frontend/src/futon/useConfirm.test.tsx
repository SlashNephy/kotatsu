import { Button, MantineProvider } from '@mantine/core';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import '../i18n';
import { theme } from './theme';
import { useConfirm } from './useConfirm';

afterEach(cleanup);

function setup() {
  const onConfirm = vi.fn<() => void>();
  const onCancel = vi.fn<() => void>();
  function Target() {
    const { confirm, modal } = useConfirm();

    return (
      <>
        <Button
          onClick={() =>
            confirm({
              title: 'トークンを取り消す',
              message: '使えなくなります',
              confirmLabel: '取り消す',
              onConfirm,
              onCancel,
            })
          }
        >
          開く
        </Button>
        {modal}
      </>
    );
  }
  render(
    <MantineProvider env="test" theme={theme}>
      <Target />
    </MantineProvider>,
  );
  fireEvent.click(screen.getByRole('button', { name: '開く' }));
  const dialog = within(screen.getByRole('dialog', { name: 'トークンを取り消す' }));

  return { onConfirm, onCancel, dialog };
}

describe('useConfirm', () => {
  test('操作の名前のボタンを押すまで行わず、押すと閉じて 1 回だけ行う', () => {
    const { onConfirm, onCancel, dialog } = setup();
    expect(dialog.getByText('使えなくなります')).toBeDefined();
    expect(onConfirm).not.toHaveBeenCalled();

    fireEvent.click(dialog.getByRole('button', { name: '取り消す' }));

    expect(onConfirm).toHaveBeenCalledOnce();
    expect(onCancel).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  test.each(['キャンセル', '閉じる'])('「%s」を押すと、行わずに閉じる', (name) => {
    const { onConfirm, onCancel, dialog } = setup();

    fireEvent.click(dialog.getByRole('button', { name }));

    expect(onConfirm).not.toHaveBeenCalled();
    expect(onCancel).toHaveBeenCalledOnce();
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});
