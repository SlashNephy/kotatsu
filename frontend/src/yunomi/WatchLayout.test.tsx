import { MantineProvider } from '@mantine/core';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import '../i18n';
import { defaultTimeZone, setTimeZone, timeZone, TimeZoneContext } from '../futon/timeZone';
import { WatchDescription, WatchHeading } from './WatchLayout';

afterEach(() => {
  cleanup();
  setTimeZone(defaultTimeZone);
});

describe('WatchDescription', () => {
  test('説明の後に、番組の詳細の見出しと本文を続ける (#1646)', () => {
    render(
      <MantineProvider env="test">
        <WatchDescription
          text="都市伝説を回収する少年"
          extended={[
            { heading: '出演者', text: '【声】こたつ' },
            { heading: '', text: '' },
          ]}
        />
      </MantineProvider>,
    );

    // 畳んでいる間は説明だけを出し、「もっと見る」で番組の詳細を続ける。
    expect(screen.getByText('都市伝説を回収する少年')).toBeTruthy();
    expect(screen.queryByText('出演者')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'もっと見る' }));
    expect(screen.getByText('出演者')).toBeTruthy();
    expect(screen.getByText('【声】こたつ')).toBeTruthy();
  });

  test('畳んでいる間は説明のカードのどこを押しても開き、開いたあとは押しても閉じない', () => {
    render(
      <MantineProvider env="test">
        <WatchDescription
          text="都市伝説を回収する少年"
          extended={[{ heading: '出演者', text: '【声】こたつ' }]}
        />
      </MantineProvider>,
    );

    fireEvent.click(screen.getByText('都市伝説を回収する少年'));
    expect(screen.getByText('出演者')).toBeTruthy();
    // 開いたあとは本文を選んだりリンクを押したりできるよう、カードを押しても閉じない。
    fireEvent.click(screen.getByText('【声】こたつ'));
    expect(screen.getByText('出演者')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '閉じる' }));
    expect(screen.queryByText('出演者')).toBeNull();
  });

  test('説明が空でも、番組の詳細があれば出す', () => {
    render(
      <MantineProvider env="test">
        <WatchDescription text="" extended={[{ heading: '番組内容', text: 'みかんを食べる' }]} />
      </MantineProvider>,
    );

    expect(screen.getByText('番組内容')).toBeTruthy();
  });

  test('説明も番組の詳細も空なら、何も出さない', () => {
    const { container } = render(
      <MantineProvider env="test">
        <WatchDescription text=" " extended={[]} />
      </MantineProvider>,
    );

    expect(container.querySelector('p')).toBeNull();
  });
});

describe('WatchHeading', () => {
  test('画面がタイムゾーンを渡したら、今のタイムゾーンを変えずに、そのタイムゾーンで放送の時間を書く (#2331)', () => {
    render(
      <MantineProvider env="test">
        <TimeZoneContext value="Europe/London">
          <WatchHeading
            title="みかんの時間"
            serviceName="こたつテレビ"
            serviceLogoUrl={null}
            time={{ startAt: '2020-11-28T12:00:00Z', endAt: '2020-11-28T12:30:00Z' }}
          />
        </TimeZoneContext>
      </MantineProvider>,
    );

    expect(screen.getByText(/2020\/11\/28\(土\) 12:00.*12:30/)).toBeTruthy();
    expect(timeZone()).toBe(defaultTimeZone);
  });
});
