import { MantineProvider } from '@mantine/core';
import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test } from 'vitest';

import { WatchPanel, type WatchPanelTab } from './WatchPanel';

afterEach(() => {
  cleanup();
});

const jikkyo: WatchPanelTab = { value: 'jikkyo', label: '実況', content: <p>コメント</p> };
const captions: WatchPanelTab = { value: 'captions', label: '字幕', content: <p>字幕の行</p> };
const guide: WatchPanelTab = { value: 'guide', label: '番組表', content: <p>番組の行</p> };
const remote: WatchPanelTab = {
  value: 'remote',
  label: 'リモコン',
  content: <p>リモコンの内容</p>,
};
const info: WatchPanelTab = { value: 'info', label: '情報', content: <p>情報の内容</p> };

function panel(tabs: readonly WatchPanelTab[]) {
  return (
    <MantineProvider env="test">
      <WatchPanel label="右の列" tabs={tabs} />
    </MantineProvider>
  );
}

describe('WatchPanel', () => {
  test('見出しは、渡した順によらず、番組表、字幕、実況、リモコン、情報の順に並べる', () => {
    render(panel([info, remote, jikkyo, captions, guide]));

    expect(screen.getAllByRole('radio').map((radio) => radio.getAttribute('value'))).toEqual([
      'guide',
      'captions',
      'jikkyo',
      'remote',
      'info',
    ]);
  });

  test('選ぶまでは並びの先頭の内容を出し、後から先頭に入った内容に移る', () => {
    // 実況の過去ログは字幕の後ろに並ぶので、読み込めて足されても、字幕のまま。
    const { rerender } = render(panel([captions]));
    expect(screen.getByText('字幕の行')).toBeDefined();
    rerender(panel([jikkyo, captions]));
    expect(screen.getByText('字幕の行')).toBeDefined();

    rerender(panel([jikkyo, captions, guide]));
    expect(screen.getByText('番組の行')).toBeDefined();
    expect(screen.queryByText('字幕の行')).toBeNull();
  });

  test('選んだ内容は、ほかの内容が足されても保つ', async () => {
    const { rerender } = render(panel([jikkyo, captions]));
    await userEvent.click(screen.getByText('字幕'));
    expect(screen.getByText('字幕の行')).toBeDefined();

    const other: WatchPanelTab = { value: 'other', label: 'ほか', content: <p>ほかの内容</p> };
    rerender(panel([other, jikkyo, captions]));
    expect(screen.getByText('字幕の行')).toBeDefined();
  });

  test('選んだ内容がなくなったら、先頭に戻る', async () => {
    const { rerender } = render(panel([jikkyo, captions]));
    await userEvent.click(screen.getByText('実況'));
    // ライブ視聴で、実況を切ったとき。
    rerender(panel([captions]));
    expect(screen.getByText('字幕の行')).toBeDefined();
  });

  test('内容が 1 つなら、切り替えを出さず見出しだけにする', () => {
    render(panel([captions]));
    expect(screen.queryByRole('radiogroup')).toBeNull();
    expect(screen.getByText('字幕')).toBeDefined();
  });
});
