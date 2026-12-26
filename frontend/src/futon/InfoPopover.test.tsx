import { MantineProvider } from '@mantine/core';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import '../i18n';
import { InfoPopover } from './InfoPopover';

afterEach(cleanup);

describe('InfoPopover', () => {
  test('押すまで説明を出さず、押すと出し、Esc で閉じる', () => {
    render(
      <MantineProvider env="test">
        <InfoPopover name="除外するキーワード">一致する番組を除きます</InfoPopover>
      </MantineProvider>,
    );
    expect(screen.queryByText('一致する番組を除きます')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: '除外するキーワードの説明' }));
    const description = screen.getByText('一致する番組を除きます');

    fireEvent.keyDown(description, { key: 'Escape' });
    expect(screen.queryByText('一致する番組を除きます')).toBeNull();
  });
});
