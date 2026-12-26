import { MantineProvider } from '@mantine/core';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import '../i18n';
import { NameDialog } from './NameDialog';

afterEach(cleanup);

function Example({
  onSubmit,
}: {
  onSubmit: (name: string, failed: (message: string) => void) => void;
}) {
  const [opened, setOpened] = useState(true);

  return (
    <MantineProvider env="test">
      <button type="button" onClick={() => setOpened(true)}>
        開く
      </button>
      <NameDialog
        opened={opened}
        title="名前を変更"
        label="名前"
        submitLabel="変更"
        initialName="こたつ"
        saving={false}
        validate={(name) => (name === 'みかん' ? 'ほかと同じ名前です' : null)}
        onClose={() => setOpened(false)}
        onSubmit={onSubmit}
      />
    </MantineProvider>
  );
}

const input = () => screen.getByRole<HTMLInputElement>('textbox', { name: '名前' });
const type = (value: string) => fireEvent.change(input(), { target: { value } });
const submit = () => screen.getByRole<HTMLButtonElement>('button', { name: '変更' });

describe('NameDialog', () => {
  test('前後の空白を除いた名前を渡す', () => {
    const onSubmit = vi.fn();
    render(<Example onSubmit={onSubmit} />);

    type('  ざぶとん ');
    fireEvent.click(submit());

    expect(onSubmit).toHaveBeenCalledWith('ざぶとん', expect.any(Function));
  });

  test.each([
    { name: '空白だけの名前', value: '  ', reason: null },
    { name: '使えない名前', value: 'みかん', reason: 'ほかと同じ名前です' },
  ])('$name は、Enter でも送れない', ({ value, reason }) => {
    const onSubmit = vi.fn();
    render(<Example onSubmit={onSubmit} />);

    type(value);
    fireEvent.submit(input());

    expect(submit().disabled).toBe(true);
    expect(onSubmit).not.toHaveBeenCalled();
    if (reason !== null) {
      expect(screen.getByText(reason)).toBeTruthy();
    }
  });

  test('保存できなければ理由を出し、開き直すと、理由を消して元の名前に戻す', () => {
    render(<Example onSubmit={(_name, failed) => failed('保存できませんでした')} />);
    type('ざぶとん');
    fireEvent.click(submit());
    expect(screen.getByText('保存できませんでした')).toBeTruthy();
    expect(input().value).toBe('ざぶとん');

    fireEvent.click(screen.getByRole('button', { name: 'キャンセル' }));
    fireEvent.click(screen.getByText('開く'));

    expect(screen.queryByText('保存できませんでした')).toBeNull();
    expect(input().value).toBe('こたつ');
  });
});
