import { MantineProvider, TextInput } from '@mantine/core';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import '../i18n';
import { InfoField, InfoSwitch } from './InfoField';

afterEach(cleanup);

describe('InfoSwitch', () => {
  test('説明は info のアイコンを押すまで出さず、押してもスイッチを切り替えない', () => {
    const onChange = vi.fn();
    render(
      <MantineProvider env="test">
        <InfoSwitch name="低遅延" info="遅れを小さくします" checked={false} onChange={onChange} />
      </MantineProvider>,
    );
    // 名前が完全に一致するので、アイコンの名前がスイッチの名前に混ざっていない。
    const input = screen.getByRole('switch', { name: '低遅延' });
    expect(screen.queryByText('遅れを小さくします')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: '低遅延の説明' }));
    expect(screen.getByText('遅れを小さくします')).toBeDefined();
    expect(onChange).not.toHaveBeenCalled();

    fireEvent.click(input);
    expect(onChange).toHaveBeenCalledOnce();
  });
});

describe('InfoField', () => {
  test('欄の名前を入力欄に結びつけ、説明は info のアイコンを押したときに出す', () => {
    render(
      <MantineProvider env="test">
        <InfoField name="郵便番号" info="地域を選びます">
          {(id) => <TextInput id={id} />}
        </InfoField>
      </MantineProvider>,
    );
    expect(screen.getByRole('textbox', { name: '郵便番号' })).toBeDefined();
    expect(screen.queryByText('地域を選びます')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: '郵便番号の説明' }));
    expect(screen.getByText('地域を選びます')).toBeDefined();
  });
});
