import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import { startTransition, useState } from 'react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createTestEnvironment, renderWithRouter } from '../test/route';
import { GuideGrid, type GuideColumn } from './GuideGrid';
import { broadcastDay } from './layout';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const hour = 3_600_000;
const day = broadcastDay(Date.parse('2026-12-25T12:00:00Z'));

// column は、1 時間ごとに番組が並ぶカラム。shortMinutes が 0 でなければ、正時の前をその長さの番組にし、目盛りを伸ばす。
function column(id: string, shortMinutes: number): GuideColumn {
  const program = (startAt: number, endAt: number) => ({
    id: `${id}:${startAt}`,
    startAt,
    endAt,
    endUndecided: false,
    name: '番組',
    genre: undefined,
    shared: false,
    reserved: false,
    watchReserved: false,
    recorded: false,
  });
  const programs = Array.from({ length: 24 }, (_, i) => {
    const start = day.from + i * hour;
    const short = start + hour - shortMinutes * 60_000;

    return shortMinutes === 0
      ? [program(start, start + hour)]
      : [program(start, short), program(short, start + hour)];
  });

  return { id, name: id, logoUrl: null, programs: programs.flat() };
}

// Shown は、番組表に出すもの。day と scrollTime は、省くと 12 月 25 日と、その始まりから 15 時間後にする。
type Shown = {
  columns: GuideColumn[];
  columnsKey: string;
  scrollKey: number;
  day?: { from: number; to: number };
  scrollTime?: number | null;
};

// renderGrid は、番組表を描き、出すものを差し替える show を返す。showLater は、画面が変わるのを待たずに差し替える。
async function renderGrid(initial: Shown) {
  let show: (next: Shown) => void = () => undefined;
  function Host() {
    const [shown, setShown] = useState(initial);
    show = setShown;

    return (
      <GuideGrid
        window={shown.day ?? day}
        columns={shown.columns}
        columnsKey={shown.columnsKey}
        scrollKey={shown.scrollKey}
        scrollTime={shown.scrollTime === undefined ? day.from + 15 * hour : shown.scrollTime}
        now={0}
        onSelect={() => undefined}
      />
    );
  }
  await renderWithRouter(
    <Host />,
    createTestEnvironment(() => undefined),
  );

  return {
    show: (next: Shown) => act(() => show(next)),
    showLater: (next: Shown) => startTransition(() => show(next)),
  };
}

const scroller = () => screen.getByTestId('guide-scroller');

// hourTop は、時刻の軸に書いた hour 時の線の位置。
const hourTop = (label: string) => Number.parseFloat(screen.getByText(label).style.top);

// scrollTo は、top までスクロールし、番組表がその位置を読むまで待つ。
async function scrollTo(top: number) {
  scroller().scrollTop = top;
  fireEvent.scroll(scroller());
  await act(() => new Promise((resolve) => requestAnimationFrame(() => resolve(undefined))));
}

const stretched = [column('短い番組のある局', 3)];
const even = [column('短い番組のない局', 0)];

describe('GuideGrid のスクロールの位置', () => {
  test('種別やビューを変えたら、目盛りの伸び方が違っても、上端の時刻を保つ', async () => {
    const { show } = await renderGrid({ columns: stretched, columnsKey: 'GR', scrollKey: 0 });
    await scrollTo(hourTop('22'));
    const before = hourTop('22');

    show({ columns: even, columnsKey: 'BS', scrollKey: 0 });

    expect(hourTop('22')).not.toBe(before);
    expect(scroller().scrollTop).toBeCloseTo(hourTop('22'));

    show({ columns: stretched, columnsKey: 'GR', scrollKey: 0 });

    expect(scroller().scrollTop).toBeCloseTo(before);
  });

  // 描き直した後にブラウザがスクロールのイベントを送ると、新しい目盛りと前の位置の組から、見ていた時刻を誤って読む。
  test('種別を変えたら、描き直したときには、上端の時刻に合わせ終えている', async () => {
    const { showLater } = await renderGrid({ columns: stretched, columnsKey: 'GR', scrollKey: 0 });
    await scrollTo(hourTop('22'));
    const before = hourTop('22');
    // act は、遅らせて走る effect まで済ませてから返るので、使わない。
    vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', false);
    const drawn = new Promise<{ line: number; top: number }>((resolve) => {
      const observer = new MutationObserver(() => {
        observer.disconnect();
        resolve({ line: hourTop('22'), top: scroller().scrollTop });
      });
      observer.observe(scroller(), { attributes: true, childList: true, subtree: true });
    });

    showLater({ columns: even, columnsKey: 'BS', scrollKey: 0 });

    const { line, top } = await drawn;
    expect(line).not.toBe(before);
    expect(top).toBeCloseTo(line);
  });

  test('スクロールのイベントが届く前に種別を変えたら、動かした先の時刻を保つ', async () => {
    const { show } = await renderGrid({ columns: stretched, columnsKey: 'GR', scrollKey: 0 });
    await scrollTo(hourTop('21'));
    scroller().scrollTop = hourTop('22');

    show({ columns: even, columnsKey: 'BS', scrollKey: 0 });

    expect(scroller().scrollTop).toBeCloseTo(hourTop('22'));
  });

  // scrollTop は小数を持ち、scrollHeight と clientHeight は整数に丸めた値なので、下端の位置は 1px まで食い違う。
  test.each([
    { name: '整数の位置', rounding: 0 },
    { name: '丸めた高さより手前の、小数の位置', rounding: 0.5 },
  ])(
    '種別を変えて番組表が短くなり、ブラウザが位置を下端 ($name) に縮めても、見ていた時刻を保つ',
    async ({ rounding }) => {
      const { show } = await renderGrid({ columns: stretched, columnsKey: 'GR', scrollKey: 0 });
      await scrollTo(hourTop('22'));
      const before = hourTop('22');
      // 高さが足りなくなると、ブラウザは scrollTop を下端に縮める。
      const bottom = before - 500;
      let top = before;
      Object.defineProperties(scroller(), {
        clientHeight: { configurable: true, value: 800 },
        scrollHeight: { configurable: true, value: bottom + 800 },
        scrollTop: {
          configurable: true,
          get: () => Math.min(top, bottom - rounding),
          set: (value: number) => {
            top = value;
          },
        },
      });

      show({ columns: even, columnsKey: 'BS', scrollKey: 0 });

      expect(top).toBeCloseTo(hourTop('22'));
    },
  );

  test('種別を変えて位置が大きく動いても、スクロールのイベントを待たずに、動いた先の番組を描く', async () => {
    // jsdom は配置を計算しないので、カラムを描く幅を渡す。
    vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(1200);
    // 5 分の番組だけが並ぶ局。1 日を通して目盛りが伸びる。
    const minutes = 5 * 60_000;
    const [first] = stretched[0]!.programs;
    const dense = {
      ...stretched[0]!,
      programs: Array.from({ length: 288 }, (_, i) => ({
        ...first!,
        id: `dense:${i}`,
        startAt: day.from + i * minutes,
        endAt: day.from + (i + 1) * minutes,
      })),
    };
    const { show } = await renderGrid({ columns: [dense], columnsKey: 'GR', scrollKey: 0 });
    await scrollTo(hourTop('22'));
    const before = hourTop('22');

    show({ columns: even, columnsKey: 'BS', scrollKey: 0 });

    const tops = Array.from(
      scroller().querySelectorAll<HTMLElement>('[data-program-id]'),
      (program) => Number.parseFloat(program.style.top),
    );
    // 描く範囲は、見えている範囲の上下 600px まで。動く前の位置で描くと、動いた先の上端の番組が抜ける。
    expect(before - hourTop('22')).toBeGreaterThan(600);
    expect(Math.min(...tops)).toBeLessThanOrEqual(hourTop('22'));
  });

  test('種別と日付を同時に変えても、見ていた時刻を保つ', async () => {
    const { show } = await renderGrid({ columns: stretched, columnsKey: 'GR', scrollKey: 0 });
    await scrollTo(hourTop('22'));

    show({
      columns: [],
      columnsKey: 'BS',
      scrollKey: 0,
      day: broadcastDay(day.to),
      scrollTime: null,
    });

    expect(scroller().scrollTop).toBeCloseTo(hourTop('22'));
  });

  test('scrollKey で移った後に種別を変えたら、移った先の時刻を保つ', async () => {
    const { show } = await renderGrid({ columns: stretched, columnsKey: 'GR', scrollKey: 0 });
    await scrollTo(hourTop('22'));
    show({ columns: stretched, columnsKey: 'GR', scrollKey: 1 });

    show({ columns: even, columnsKey: 'BS', scrollKey: 1 });

    // 始まりから 15 時間後は 19 時。上に 30 分ほど空けるので、18 時台が上端に来る。
    expect(scroller().scrollTop).toBeGreaterThan(hourTop('18'));
    expect(scroller().scrollTop).toBeLessThan(hourTop('19'));
  });

  test('番組を読み直しただけなら、目盛りが変わっても、スクロールの位置を動かさない', async () => {
    const { show } = await renderGrid({ columns: stretched, columnsKey: 'GR', scrollKey: 0 });
    const top = hourTop('22');
    await scrollTo(top);

    show({ columns: even, columnsKey: 'GR', scrollKey: 0 });

    expect(hourTop('22')).not.toBe(top);
    expect(scroller().scrollTop).toBe(top);
  });

  test('番組を読み直して目盛りが変わった後に種別を変えたら、読み直した後に見えていた時刻を保つ', async () => {
    const { show } = await renderGrid({ columns: stretched, columnsKey: 'GR', scrollKey: 0 });
    // 目盛りが縮んだ後の 23 時の位置へ、縮む前にスクロールしておく。
    show({ columns: even, columnsKey: 'GR', scrollKey: 0 });
    const top = hourTop('23');
    show({ columns: stretched, columnsKey: 'GR', scrollKey: 0 });
    await scrollTo(top);
    show({ columns: even, columnsKey: 'GR', scrollKey: 0 });

    show({ columns: stretched, columnsKey: 'BS', scrollKey: 0 });

    expect(scroller().scrollTop).toBeCloseTo(hourTop('23'));
  });

  test('種別と同時に scrollKey を変えたら、scrollTime へスクロールする', async () => {
    const { show } = await renderGrid({ columns: stretched, columnsKey: 'GR', scrollKey: 0 });
    await scrollTo(hourTop('22'));

    show({ columns: even, columnsKey: 'BS', scrollKey: 1 });

    // 始まりから 15 時間後は 19 時。上に 30 分空ける。
    expect(scroller().scrollTop).toBeCloseTo(hourTop('19') - 90);
  });

  test('scrollTime を渡さずに日付を変えたら、目盛りの伸び方が違っても、同じ時間帯を上端に出す', async () => {
    const { show } = await renderGrid({ columns: stretched, columnsKey: 'GR', scrollKey: 0 });
    await scrollTo(hourTop('22'));
    const before = hourTop('22');

    // 次の日の番組表には、短い番組がない。
    show({
      columns: [],
      columnsKey: 'GR',
      scrollKey: 0,
      day: broadcastDay(day.to),
      scrollTime: null,
    });

    expect(hourTop('22')).not.toBe(before);
    expect(scroller().scrollTop).toBeCloseTo(hourTop('22'));
  });
});

describe('GuideGrid の番組名', () => {
  // named は、19 時に始まる minutes 分の番組だけがあるカラム。
  const named = (name: string, minutes: number, shared = false): GuideColumn => {
    const base = column('局', 0);
    const first = base.programs[15]!;

    return {
      ...base,
      programs: [{ ...first, name, shared, endAt: first.startAt + minutes * 60_000 }],
    };
  };
  const cell = async (target: GuideColumn) => {
    // jsdom は大きさを計算しないので、カラムと番組が見えている範囲に入る大きさを返す。
    vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(800);
    vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(800);
    await renderGrid({ columns: [target], columnsKey: 'GR', scrollKey: 0 });

    return screen.getByRole('button', { name: /19:00/ });
  };
  const height = (element: HTMLElement) => Number.parseFloat(element.style.height);

  test('短い番組でも、番組名の行の数に合わせて枠を高くする', async () => {
    expect(height(await cell(named('天気予報', 1)))).toBe(24);
    cleanup();
    expect(height(await cell(named('ニュースと気象情報 関東・甲信越', 1)))).toBeGreaterThan(24);
  });

  test('枠に収まらない番組名でも、マークを読み上げに残す', async () => {
    const button = await cell(named(`${'鍋'.repeat(80)}🈑🈞`, 1));

    expect(button.textContent).toContain('字 再');
  });
});
