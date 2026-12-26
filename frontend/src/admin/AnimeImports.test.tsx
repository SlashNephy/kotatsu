import { MantineProvider } from '@mantine/core';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import '../i18n';
import { AnimeImports } from './AnimeImports';

afterEach(cleanup);

const ok = {
  source: 'SAYA_DEFINITIONS',
  checkedAt: '2026-12-26T15:00:00Z',
  importedAt: '2026-12-26T15:00:00Z',
  itemCount: 15320,
  error: null,
} as const;

function row(item: Parameters<typeof AnimeImports>[0]['imports'][number]) {
  render(
    <MantineProvider env="test">
      <AnimeImports imports={[item]} />
    </MantineProvider>,
  );

  return within(screen.getAllByRole('row')[1]!);
}

describe('AnimeImports', () => {
  test('取り込めている行には、件数と日時を出し、状態を出さない', () => {
    const cells = row(ok).getAllByRole('cell');
    expect(cells[1]?.textContent).toBe('15,320');
    expect(cells[2]?.textContent).toBe('2026/12/27 00:00');
    expect(cells[3]?.textContent).toBe('');
  });

  test('取り込めなかった行には「失敗」を出し、理由は info のアイコンを押したときに出す', () => {
    const cells = row({ ...ok, checkedAt: '2026-12-26T16:00:00Z', error: '503' });
    // 前に取り込んだ件数と日時は残す。
    expect(cells.getByRole('cell', { name: '15,320' })).toBeDefined();
    expect(cells.getByText('失敗')).toBeDefined();
    expect(screen.queryByText(/503/)).toBeNull();

    fireEvent.click(cells.getByRole('button', { name: 'チャンネルの対応の失敗の説明' }));
    expect(screen.getByText('2026/12/27 01:00に取り込めませんでした：503')).toBeDefined();
  });

  test('一度も取り込んでいなければ「未取り込み」を出し、失敗していれば「失敗」だけを出す', () => {
    expect(row({ ...ok, importedAt: null, itemCount: 0 }).getByText('未取り込み')).toBeDefined();
    cleanup();

    const failed = row({ ...ok, importedAt: null, itemCount: 0, error: '503' });
    expect(failed.getByText('失敗')).toBeDefined();
    expect(failed.queryByText('未取り込み')).toBeNull();
  });
});
