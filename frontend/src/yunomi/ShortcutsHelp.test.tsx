import { MantineProvider } from '@mantine/core';
import { cleanup, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import '../i18n';
import { keyText, ShortcutsHelp } from './ShortcutsHelp';

afterEach(() => {
  cleanup();
});

describe('ShortcutsHelp', () => {
  test('今使える操作のうち、キーを割り当てたものを、登録簿の順に並べる', () => {
    render(
      <MantineProvider env="test">
        <ShortcutsHelp
          opened
          onClose={() => {}}
          // seekTo はキーを割り当てていないので、並べない。
          commands={{ seekBackward: () => {}, seekTo: () => {}, togglePlay: () => {} }}
          target={{ current: null }}
        />
      </MantineProvider>,
    );

    const rows = screen.getAllByRole('row').map((row) =>
      within(row)
        .getAllByRole('cell')
        .map((cell) => cell.textContent),
    );
    expect(rows).toEqual([
      ['再生と一時停止', 'Spacek'],
      ['10 秒戻る', '←j'],
    ]);
  });

  test('Shift と一緒に押す文字のキーは、Shift と文字に分けて並べる', () => {
    render(
      <MantineProvider env="test">
        <ShortcutsHelp
          opened
          onClose={() => {}}
          commands={{ nextEpisode: () => {} }}
          target={{ current: null }}
        />
      </MantineProvider>,
    );

    expect(
      screen.getAllByText(/^(Shift|N)$/, { selector: 'kbd' }).map((key) => key.textContent),
    ).toEqual(['Shift', 'N']);
  });

  test('ライブ視聴では、データ放送を出している間に使えるキーも並べる', () => {
    render(
      <MantineProvider env="test">
        <ShortcutsHelp
          opened
          onClose={() => {}}
          commands={{ togglePlay: () => {} }}
          target={{ current: null }}
          dataBroadcast
        />
      </MantineProvider>,
    );

    const rows = screen.getAllByRole('row').map((row) =>
      within(row)
        .getAllByRole('cell')
        .map((cell) => cell.textContent),
    );
    expect(rows).toEqual([
      ['再生と一時停止', 'Spacek'],
      ['矢印', 'Alt↑↓←→'],
      ['決定', 'Enter'],
      ['戻る', 'Backspace'],
      ['青・赤・緑・黄', 'AltBRGY'],
      ['数字', '0 〜 9'],
    ]);
  });
});

describe('keyText', () => {
  test.each([
    { key: 'N', want: 'Shift+N' },
    { key: 'n', want: 'n' },
    { key: 'Shift+ArrowLeft', want: 'Shift+←' },
    { key: ' ', want: 'Space' },
    { key: '?', want: '?' },
    { key: '+', want: '+' },
  ])('$key は $want と書く', ({ key, want }) => {
    expect(keyText(key)).toBe(want);
  });
});
