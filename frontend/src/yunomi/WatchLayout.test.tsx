import { MantineProvider } from '@mantine/core';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import '../i18n';
import { defaultTimeZone, setTimeZone, timeZone, TimeZoneContext } from '../futon/timeZone';
import { WatchDescription, WatchHeading, WatchLayout } from './WatchLayout';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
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

  test('説明も番組の詳細も空でも、再生元の情報があれば出し、開く操作は出さない (#2835)', () => {
    render(
      <MantineProvider env="test">
        <WatchDescription text="" header={<p>こたつの時間.m2ts</p>} />
      </MantineProvider>,
    );

    expect(screen.getByText('こたつの時間.m2ts')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'もっと見る' })).toBeNull();
  });

  test('開いた後に説明がなくなったら、再生元の情報だけを出す (#2835)', () => {
    const card = (text: string) => (
      <MantineProvider env="test">
        <WatchDescription
          text={text}
          extended={text === '' ? [] : [{ heading: '出演者', text: '【声】こたつ' }]}
          footer={<p>こたつの時間.m2ts</p>}
        />
      </MantineProvider>
    );
    const { rerender } = render(card('都市伝説を回収する少年'));
    fireEvent.click(screen.getByRole('button', { name: 'もっと見る' }));
    rerender(card(''));

    expect(screen.getByText('こたつの時間.m2ts')).toBeTruthy();
    expect(screen.queryByRole('button')).toBeNull();
  });

  test('再生元の情報は、説明を畳んでいる間も開いた後も出す (#2835)', () => {
    render(
      <MantineProvider env="test">
        <WatchDescription
          text="都市伝説を回収する少年"
          extended={[{ heading: '出演者', text: '【声】こたつ' }]}
          header={<p>こたつの時間.m2ts</p>}
          footer={<p>まだ生成していません</p>}
        />
      </MantineProvider>,
    );

    // 再生元の情報は、説明を挟んで先頭と下端に出す。
    const texts = () => screen.getAllByText(/./, { selector: 'p' }).map((p) => p.textContent);
    expect(texts()).toEqual([
      'こたつの時間.m2ts',
      '都市伝説を回収する少年',
      'まだ生成していません',
    ]);
    fireEvent.click(screen.getByRole('button', { name: 'もっと見る' }));
    expect(texts()).toEqual([
      'こたつの時間.m2ts',
      '都市伝説を回収する少年',
      '出演者',
      '【声】こたつ',
      'まだ生成していません',
    ]);
  });
});

describe('WatchLayout', () => {
  // wheel は、要素の上でホイールを回し、ページのスクロールを止めたかを返す。
  const wheel = (element: Element) => {
    const event = new WheelEvent('wheel', { deltaY: 100, bubbles: true, cancelable: true });
    element.dispatchEvent(event);

    return event.defaultPrevented;
  };
  const renderLayout = (wide: boolean) => {
    const matchMedia = window.matchMedia;
    // setup.ts の matchMedia は素のオブジェクトを返すので、matches だけを書き換える。
    vi.spyOn(window, 'matchMedia').mockImplementation((query) =>
      Object.assign(matchMedia(query), { matches: wide }),
    );
    render(
      <MantineProvider env="test">
        <WatchLayout
          player={null}
          info={null}
          panel={
            <>
              <p>見出し</p>
              <div data-testid="list" style={{ overflowY: 'auto' }}>
                <p>一覧</p>
              </div>
            </>
          }
          side={null}
        />
      </MantineProvider>,
    );
  };

  test('広い画面では、枠の一覧の外でホイールを回してもページをスクロールさせず、スクロールできる一覧の上では一覧に任せる', () => {
    renderLayout(true);

    expect(wheel(screen.getByText('見出し'))).toBe(true);
    // jsdom は大きさを測らないので、一覧の内容がはみ出しているとして高さを与える。
    const list = screen.getByTestId('list');
    Object.defineProperty(list, 'clientHeight', { value: 100 });
    Object.defineProperty(list, 'scrollHeight', { value: 300 });
    expect(wheel(screen.getByText('一覧'))).toBe(false);
    // ピンチでの拡大は一覧の外でも止めない。
    const pinch = new WheelEvent('wheel', {
      deltaY: 100,
      ctrlKey: true,
      bubbles: true,
      cancelable: true,
    });
    screen.getByText('見出し').dispatchEvent(pinch);
    expect(pinch.defaultPrevented).toBe(false);
  });

  test('狭い画面では、枠をページの中に並べるので、ページのスクロールを止めない', () => {
    renderLayout(false);

    expect(wheel(screen.getByText('見出し'))).toBe(false);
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
