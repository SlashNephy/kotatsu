import { MantineProvider } from '@mantine/core';
import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { DraftNumberInput } from './DraftNumberInput';

afterEach(cleanup);

// Field は、値を 20 の倍数に丸め、空の欄では変えずにおく、呼び出し側の例。step が 1 なら、丸めずに、空の欄を null にする。
function Field({ initial, step }: { initial: number; step: number }) {
  const [value, setValue] = useState<number | null>(initial);

  return (
    <MantineProvider env="test">
      <DraftNumberInput
        aria-label="数"
        value={value}
        onChange={(next) => {
          if (step === 1) {
            setValue(next);
          } else if (next !== null) {
            setValue(Math.round(next / step) * step);
          }
        }}
        min={-10}
        max={500}
        allowDecimal={false}
      />
      <output>{String(value)}</output>
    </MantineProvider>
  );
}

const input = () => screen.getByRole<HTMLInputElement>('textbox', { name: '数' });
const value = () => screen.getByRole('status').textContent;

describe('DraftNumberInput', () => {
  test.each([
    { name: '負の数', initial: 5, step: 1, keys: '-3', want: '-3' },
    { name: '途中の値が丸められる数', initial: 200, step: 20, keys: '300', want: '300' },
    { name: '離れたら丸める数', initial: 200, step: 20, keys: '215', want: '220' },
    { name: '上限を超える数', initial: 200, step: 20, keys: '900', want: '500' },
  ])('$name に打ち直すと、打ったとおりの値になる', async ({ initial, step, keys, want }) => {
    const user = userEvent.setup();
    render(<Field initial={initial} step={step} />);

    await user.tripleClick(input());
    await user.keyboard(keys);
    expect(input().value).toBe(keys);
    await user.tab();

    expect(value()).toBe(want);
    expect(input().value).toBe(want);
  });

  test('空にしてから打ち直すと、前の値の数字がつながらない', async () => {
    const user = userEvent.setup();
    render(<Field initial={60} step={20} />);

    await user.click(input());
    await user.keyboard('{Backspace}{Backspace}');
    expect(input().value).toBe('');
    await user.keyboard('100');
    await user.tab();

    expect(value()).toBe('100');
  });

  test('空のまま離れると、値を変えない呼び出し側では、今の値に戻す', async () => {
    const user = userEvent.setup();
    render(<Field initial={60} step={20} />);

    await user.clear(input());
    await user.tab();

    expect(input().value).toBe('60');
  });

  test('小数の部分を消すと、残った整数の値になる', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn<(value: number | null) => void>();
    render(
      <MantineProvider env="test">
        <DraftNumberInput aria-label="数" value={1.5} onChange={onChange} />
      </MantineProvider>,
    );

    await user.click(input());
    await user.keyboard('{Backspace}');

    expect(input().value).toBe('1.');
    expect(onChange).toHaveBeenLastCalledWith(1);
  });

  test('「-」だけを打っている間は、値を変えない', async () => {
    const user = userEvent.setup();
    render(<Field initial={5} step={1} />);

    await user.tripleClick(input());
    await user.keyboard('-');

    expect(input().value).toBe('-');
    expect(value()).toBe('5');
  });

  test('空を null にする呼び出し側では、空のままにする', async () => {
    const user = userEvent.setup();
    render(<Field initial={5} step={1} />);

    await user.clear(input());
    await user.tab();

    expect(value()).toBe('null');
    expect(input().value).toBe('');
  });
});
