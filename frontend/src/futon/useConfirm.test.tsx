import { Button, MantineProvider } from '@mantine/core';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { createRef, useImperativeHandle } from 'react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import '../i18n';
import { theme } from './theme';
import { useConfirm } from './useConfirm';

afterEach(cleanup);

function setup() {
  const onConfirm = vi.fn<() => void>();
  const onCancel = vi.fn<() => void>();
  const ref = createRef<() => void>();
  function Target() {
    const { confirm, dismiss, modal } = useConfirm();
    useImperativeHandle(ref, () => dismiss, [dismiss]);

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

  return { onConfirm, onCancel, dialog, dismiss: () => ref.current?.() };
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

  // 閉じる動きの間はボタンが残るので、続けて押されることがある。描き直しをまたがずに 2 回押して、その間に押したのと同じにする。
  test('閉じるまでの間に続けて押しても、1 回だけ行う', () => {
    const { onConfirm, dialog } = setup();
    const button = dialog.getByRole('button', { name: '取り消す' });

    act(() => {
      button.click();
      button.click();
    });

    expect(onConfirm).toHaveBeenCalledOnce();
  });

  // 閉じる動きの間はボタンが残るので、閉じ始めた後に押されることもある。
  test('dismiss で閉じると、続けて押しても、行いもやめもしない', () => {
    const { onConfirm, onCancel, dialog, dismiss } = setup();
    const button = dialog.getByRole('button', { name: '取り消す' });

    act(() => {
      dismiss();
      button.click();
    });

    expect(onConfirm).not.toHaveBeenCalled();
    expect(onCancel).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  test('一度行った後も、開き直せばもう一度行える', () => {
    const { onConfirm, dialog } = setup();
    fireEvent.click(dialog.getByRole('button', { name: '取り消す' }));

    fireEvent.click(screen.getByRole('button', { name: '開く' }));
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: '取り消す' }));

    expect(onConfirm).toHaveBeenCalledTimes(2);
  });

  test.each(['キャンセル', '閉じる'])('「%s」を押すと、行わずに閉じる', (name) => {
    const { onConfirm, onCancel, dialog } = setup();

    fireEvent.click(dialog.getByRole('button', { name }));

    expect(onConfirm).not.toHaveBeenCalled();
    expect(onCancel).toHaveBeenCalledOnce();
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});
