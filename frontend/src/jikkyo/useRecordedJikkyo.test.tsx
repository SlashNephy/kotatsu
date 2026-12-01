import { act, render, renderHook, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import type { CmSection } from './alignNicolog';
import { defaultCommentSettings, type JikkyoComment } from './comments';
import { insertByTime, useRecordedJikkyo } from './useRecordedJikkyo';

// added は、モックの CommentCanvas に渡った過去ログ。canvas を作るたびに、別の配列にする。
const added: JikkyoComment[][] = [];
// canvasClock は、モックの CommentCanvas に渡った時計。
const canvasClock = vi.hoisted(() => ({ current: (): number => Number.NaN }));

vi.mock('./CommentCanvas', async () => {
  const { useImperativeHandle } = await import('react');

  return {
    CommentCanvas: ({
      ref,
      clock,
    }: {
      ref: (handle: { add: (comments: JikkyoComment[]) => void } | null) => void;
      clock: () => number;
    }) => {
      canvasClock.current = clock;
      // 本物と同じく、ハンドルは作ったときの 1 度だけ渡す。
      useImperativeHandle(ref, () => {
        const mine: JikkyoComment[] = [];
        added.push(mine);

        return { add: (comments: JikkyoComment[]) => mine.push(...comments) };
      }, []);

      return null;
    },
  };
});

// sessions は、モックの JikkyoSession。リアルタイムのコメントを、外から送れる。
const sessions = vi.hoisted(
  () =>
    [] as {
      channelId: string;
      onComment: (comment: {
        content: string;
        mail: string;
        at: number;
        postedAt?: number;
      }) => void;
      closed: boolean;
    }[],
);

vi.mock('./session', () => ({
  JikkyoSession: class {
    private readonly entry;

    constructor(
      channelId: string,
      handlers: {
        onComment: (comment: {
          content: string;
          mail: string;
          at: number;
          postedAt?: number;
        }) => void;
      },
    ) {
      this.entry = { channelId, onComment: handlers.onComment, closed: false };
      sessions.push(this.entry);
    }

    close() {
      this.entry.closed = true;
    }
  },
}));

const comments: JikkyoComment[] = [{ time: 1.5, content: 'わこつ', mail: '184' }];

afterEach(() => {
  added.length = 0;
  sessions.length = 0;
  vi.unstubAllGlobals();
});

describe('useRecordedJikkyo', () => {
  test('取った過去ログを、作り直した canvas にも渡し、実況を入れ直しても取り直さない', async () => {
    const fetchMock = vi.fn(
      async () => new Response(JSON.stringify({ channel: { id: 'jk1' }, comments })),
    );
    vi.stubGlobal('fetch', fetchMock);
    const url = '/internal/media/recordings/r/jikkyo.json';
    const { result, rerender } = renderHook(
      ({ src }: { src: string | null }) => useRecordedJikkyo(src, () => 0, true),
      {
        initialProps: { src: url as string | null },
      },
    );
    const first = render(<>{result.current.overlay}</>);
    await waitFor(() => expect(result.current.state).toEqual({ kind: 'loaded', count: 1 }));
    expect(added.at(-1)).toEqual(comments);

    // 画質を変えると、canvas を作り直す。
    first.unmount();
    render(<>{result.current.overlay}</>);
    expect(added.at(-1)).toEqual(comments);

    // 実況を切って入れ直す。
    rerender({ src: null });
    rerender({ src: url });
    await waitFor(() => expect(result.current.state).toEqual({ kind: 'loaded', count: 1 }));
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  test('取れなければ、エラーにする', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response('bad gateway', { status: 502 })),
    );
    const { result } = renderHook(() =>
      useRecordedJikkyo('/internal/media/recordings/r/jikkyo.json', () => 0, true),
    );

    await waitFor(() => expect(result.current.state).toEqual({ kind: 'error' }));
  });

  test('録画中なら、リアルタイムのコメントも受け取り、過去ログと同じ基準の位置に流す', async () => {
    // 過去ログの基準 (最初のセグメントを書き始めた時刻) は、録画を始めた時刻の 2 秒後。
    const recordedFrom = '2026-10-16T10:00:00Z';
    const origin = '2026-10-16T10:00:02Z';
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response(JSON.stringify({ channel: { id: 'jk1' }, origin, comments }))),
    );
    const live = { channelId: 'jk1', recordedFrom, gaps: [] };
    const { result } = renderHook(() =>
      useRecordedJikkyo('/internal/media/recordings/r/jikkyo.json', () => 0, true, live),
    );
    render(<>{result.current.overlay}</>);
    await waitFor(() => expect(result.current.state).toEqual({ kind: 'loaded', count: 1 }));
    expect(sessions.map((session) => session.channelId)).toEqual(['jk1']);

    // 基準の 60 秒後に届いたコメントは、60 秒の位置に流す。at は performance.now の時計。
    const at = Date.parse(origin) + 60_000 - performance.timeOrigin;
    act(() => sessions[0]!.onComment({ content: 'きたー', mail: '', at }));

    expect(added.at(-1)?.at(-1)).toEqual({ time: 60, content: 'きたー', mail: '' });
    expect(result.current.comments?.map((comment) => comment.content)).toEqual([
      'わこつ',
      'きたー',
    ]);
  });

  test('書き込まれた時刻が分かるコメントは、届いた時刻でなく、書き込まれた時刻の位置に流す (#1515)', async () => {
    const recordedFrom = '2026-10-16T10:00:00Z';
    const origin = '2026-10-16T10:00:02Z';
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response(JSON.stringify({ channel: { id: 'jk1' }, origin, comments }))),
    );
    const live = { channelId: 'jk1', recordedFrom, gaps: [] };
    const { result } = renderHook(() =>
      useRecordedJikkyo('/internal/media/recordings/r/jikkyo.json', () => 0, true, live),
    );
    render(<>{result.current.overlay}</>);
    await waitFor(() => expect(result.current.state).toEqual({ kind: 'loaded', count: 1 }));

    // 基準の 60 秒後に書き込まれ、2.5 秒遅れて届いたコメントは、60 秒の位置に流す。
    const postedAt = Date.parse(origin) + 60_000;
    const at = postedAt + 2_500 - performance.timeOrigin;
    act(() => sessions[0]!.onComment({ content: 'きたー', mail: '', at, postedAt }));

    expect(added.at(-1)?.at(-1)).toEqual({ time: 60, content: 'きたー', mail: '' });
  });

  test('録画を終えたら、リアルタイムのコメントを受け取るのをやめる', () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(
        async () => new Response(JSON.stringify({ channel: null, origin: null, comments: [] })),
      ),
    );
    const live = { channelId: 'jk1', recordedFrom: '2026-10-16T10:00:00Z', gaps: [] };
    const { rerender } = renderHook(
      ({ recording }: { recording: boolean }) =>
        useRecordedJikkyo(
          '/internal/media/recordings/r/jikkyo.json',
          () => 0,
          true,
          recording ? live : null,
        ),
      { initialProps: { recording: true } },
    );
    expect(sessions).toHaveLength(1);

    rerender({ recording: false });

    expect(sessions[0]!.closed).toBe(true);
  });

  test('過去ログが届く前に届いたリアルタイムのコメントも、過去ログといっしょに残す', async () => {
    let resolveFetch: (response: Response) => void = () => {};
    vi.stubGlobal(
      'fetch',
      vi.fn(() => new Promise<Response>((resolve) => (resolveFetch = resolve))),
    );
    const origin = '2026-10-16T10:00:02Z';
    const live = { channelId: 'jk1', recordedFrom: '2026-10-16T10:00:00Z', gaps: [] };
    const { result } = renderHook(() =>
      useRecordedJikkyo('/internal/media/recordings/r/jikkyo.json', () => 0, true, live),
    );
    act(() =>
      sessions[0]!.onComment({
        content: '先に届いた',
        mail: '',
        at: Date.parse(origin) + 90_000 - performance.timeOrigin,
      }),
    );
    resolveFetch(new Response(JSON.stringify({ channel: { id: 'jk1' }, origin, comments })));

    await waitFor(() => expect(result.current.state).toEqual({ kind: 'loaded', count: 1 }));
    expect(result.current.comments?.map((comment) => comment.content)).toEqual([
      'わこつ',
      '先に届いた',
    ]);
  });

  test('時間帯が伸びる途中に取った過去ログは、伸び終えたら取り直して置き換え、まだ渡していないコメントだけを同じ canvas に足す (#1910)', async () => {
    const tail: JikkyoComment = { time: 1_580, content: '終わり', mail: '' };
    // 伸びる途中の終わりは見込みなので、再生の終わりより後のコメントが混じることがある。
    const beyond: JikkyoComment = { time: 1_900, content: '次の番組', mail: '' };
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ channel: { id: 'jk1' }, comments: [...comments, beyond] })),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ channel: { id: 'jk1' }, comments: [...comments, tail] })),
      );
    vi.stubGlobal('fetch', fetchMock);
    const url = '/internal/media/library/f/jikkyo.json';
    const { result, rerender } = renderHook(
      ({ growing }: { growing: boolean }) =>
        useRecordedJikkyo(url, () => 0, true, null, undefined, null, null, growing),
      { initialProps: { growing: true } },
    );
    const first = render(<>{result.current.overlay}</>);
    await waitFor(() => expect(result.current.state).toEqual({ kind: 'loaded', count: 2 }));
    expect(added).toEqual([[...comments, beyond]]);

    // 伸びている間に描き直しても、再取得しない。
    rerender({ growing: true });
    expect(fetchMock).toHaveBeenCalledTimes(1);

    rerender({ growing: false });
    // 再取得している間も、取ってあるコメントを出し続ける。
    expect(result.current.comments).toEqual([...comments, beyond]);
    await waitFor(() => expect(result.current.comments).toEqual([...comments, tail]));
    expect(result.current.state).toEqual({ kind: 'loaded', count: 2 });
    expect(fetchMock).toHaveBeenCalledTimes(2);
    // canvas は作り直さず、まだ渡していないコメントだけを足す。
    expect(added).toEqual([[...comments, beyond, tail]]);

    // 画質を変えて canvas を作り直したら、再取得した過去ログを渡す。
    first.unmount();
    render(<>{result.current.overlay}</>);
    expect(added.at(-1)).toEqual([...comments, tail]);
  });

  test('伸び終えた後の取り直しに失敗しても、取ってある過去ログを出し続け、実況を入れ直したら取り直す (#1910)', async () => {
    const tail: JikkyoComment = { time: 1_580, content: '終わり', mail: '' };
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ channel: { id: 'jk1' }, comments })))
      .mockResolvedValueOnce(new Response('bad gateway', { status: 502 }))
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ channel: { id: 'jk1' }, comments: [...comments, tail] })),
      );
    vi.stubGlobal('fetch', fetchMock);
    const url = '/internal/media/library/f/jikkyo.json';
    const { result, rerender } = renderHook(
      ({ src, growing }: { src: string | null; growing: boolean }) =>
        useRecordedJikkyo(src, () => 0, true, null, undefined, null, null, growing),
      { initialProps: { src: url as string | null, growing: true } },
    );
    await waitFor(() => expect(result.current.state).toEqual({ kind: 'loaded', count: 1 }));

    rerender({ src: url, growing: false });
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
    expect(result.current.state).toEqual({ kind: 'loaded', count: 1 });
    expect(result.current.comments).toEqual(comments);

    // 実況を切って入れ直すと、まだ伸びた分を取れていないので、再取得する。
    rerender({ src: null, growing: false });
    rerender({ src: url, growing: false });
    await waitFor(() => expect(result.current.state).toEqual({ kind: 'loaded', count: 2 }));
    expect(fetchMock).toHaveBeenCalledTimes(3);
    expect(result.current.comments).toEqual([...comments, tail]);
  });
});

// part は、番組の区切りの書き込み。区切りとみなすには、同じ記号が 2 件要る。
const part = (symbol: string, time: number): JikkyoComment[] => [
  { time, content: symbol, mail: '' },
  { time: time + 1, content: symbol, mail: '' },
];

describe('useRecordedJikkyo の混ぜるコメント (#2335)', () => {
  const url = '/internal/media/recordings/r/jikkyo.json';
  const othersUrl = '/internal/media/recordings/r/jikkyo-others.json';
  const nicologUrl = '/internal/media/recordings/r/nicolog.json';
  // 録画自身の過去ログ。OP と A の区切りで、別の放送と上映会のコメントを合わせる。
  const own: JikkyoComment[] = [...part('OP', 100), ...part('A', 400)];
  // 別の放送は、録画より 10 秒遅れて放送した。210 秒のコメントは、録画の 200 秒の位置に流す。
  const other: JikkyoComment[] = [
    ...part('OP', 110),
    { time: 210, content: 'ほかの局', mail: '' },
    ...part('A', 410),
  ];
  // 上映会は、OP が 50 秒の位置にある。60 秒のコメントは、録画の 110 秒の位置に流す。
  const nicologComments: JikkyoComment[] = [
    ...part('OP', 50),
    { time: 60, content: '上映会', mail: '' },
  ];
  const cmSections: CmSection[] = [{ from: 300, to: 360 }];
  const settings = { ...defaultCommentSettings, mixOtherBroadcasts: true };

  // Player は、プレイヤーと同じく、フックが返す overlay をそのまま描く。混ぜるコメントが変わると、overlay の key も変わる。
  function Player({
    others,
    nicolog,
    live = null,
  }: {
    others: string | null;
    nicolog: { url: string; cmSections: readonly CmSection[] } | null;
    live?: { channelId: string; recordedFrom: string; gaps: [] } | null;
  }) {
    const { overlay } = useRecordedJikkyo(url, () => 0, true, live, settings, others, nicolog);

    return <>{overlay}</>;
  }

  // stubFetch は、URL ごとに応答を返す。resolve を呼ぶまで、その URL の応答を止めておける。
  function stubFetch() {
    const pending = new Map<string, () => void>();
    const bodies: Record<string, unknown> = {
      [url]: { channel: { id: 'jk1' }, origin: null, comments: own },
      [othersUrl]: { broadcasts: [{ comments: other }] },
      [nicologUrl]: { comments: nicologComments },
    };
    vi.stubGlobal(
      'fetch',
      vi.fn(
        (input: string) =>
          new Promise<Response>((resolve) => {
            const respond = () => resolve(new Response(JSON.stringify(bodies[input])));
            if (input === url) {
              respond();
            } else {
              pending.set(input, respond);
            }
          }),
      ),
    );

    return async (target: string) => {
      await waitFor(() => expect(pending.has(target)).toBe(true));
      await act(async () => pending.get(target)!());
    };
  }

  const drawn = () => added.at(-1)?.map((comment) => comment.content) ?? [];

  test.each([
    { name: '別の放送が先に届く', first: othersUrl, second: nicologUrl },
    { name: '上映会が先に届く', first: nicologUrl, second: othersUrl },
  ])('両方を使うと、$nameときも、後から届いた方も流す', async ({ first, second }) => {
    const resolve = stubFetch();
    render(<Player others={othersUrl} nicolog={{ url: nicologUrl, cmSections }} />);

    await resolve(first);
    await resolve(second);

    await waitFor(() => expect(drawn()).toContain('ほかの局'));
    expect(drawn()).toContain('上映会');
    expect(added.at(-1)).toContainEqual({ time: 200, content: 'ほかの局', mail: '' });
    expect(added.at(-1)).toContainEqual({ time: 110, content: '上映会', mail: '' });
  });

  test.each([
    {
      name: '上映会を外す',
      after: { others: othersUrl, nicolog: null },
      kept: 'ほかの局',
      removed: '上映会',
    },
    {
      name: '別の放送を外す',
      after: { others: null, nicolog: { url: nicologUrl, cmSections } },
      kept: '上映会',
      removed: 'ほかの局',
    },
  ])('両方を使った後に$nameと、外した方は流さない', async ({ after, kept, removed }) => {
    const resolve = stubFetch();
    const nicolog = { url: nicologUrl, cmSections };
    const { rerender } = render(<Player others={othersUrl} nicolog={nicolog} />);
    await resolve(othersUrl);
    await resolve(nicologUrl);
    await waitFor(() => expect(drawn()).toEqual(expect.arrayContaining(['ほかの局', '上映会'])));

    rerender(<Player {...after} />);

    expect(drawn()).toContain(kept);
    expect(drawn()).not.toContain(removed);
  });

  test('混ぜるコメントがなければ、リアルタイムのコメントが届いても canvas を作り直さない', async () => {
    stubFetch();
    const live = { channelId: 'jk1', recordedFrom: '2026-10-16T10:00:00Z', gaps: [] as [] };
    render(<Player others={othersUrl} nicolog={{ url: nicologUrl, cmSections }} live={live} />);
    await waitFor(() => expect(drawn()).toEqual(own.map((comment) => comment.content)));

    act(() => sessions[0]!.onComment({ content: 'きたー', mail: '', at: performance.now() }));
    act(() => sessions[0]!.onComment({ content: 'わこつ', mail: '', at: performance.now() }));

    expect(added).toHaveLength(1);
    expect(drawn()).toEqual([...own.map((comment) => comment.content), 'きたー', 'わこつ']);
  });
});

describe('insertByTime', () => {
  test.each([
    { name: '末尾より後なら、末尾に足す', time: 5, want: ['a', 'b', 'x'] },
    { name: '途中の時刻なら、順を崩さずに挟む', time: 1.5, want: ['a', 'x', 'b'] },
    { name: '同じ時刻なら、後ろに足す', time: 2, want: ['a', 'b', 'x'] },
  ])('$name', ({ time, want }) => {
    const list = [
      { time: 1, content: 'a', mail: '' },
      { time: 2, content: 'b', mail: '' },
    ];

    expect(insertByTime(list, { time, content: 'x', mail: '' }).map((c) => c.content)).toEqual(
      want,
    );
  });
});

describe('useRecordedJikkyo のコメントの位置', () => {
  afterEach(() => {
    window.localStorage.clear();
  });

  test.each([
    { name: 'ずらさなければ、再生位置のまま', stored: null, offset: 0, want: 10 },
    { name: '早めると、時計を進めて描く', stored: '-2000', offset: -2, want: 12 },
    { name: '遅らせると、時計を戻して描く', stored: '1500', offset: 1.5, want: 8.5 },
  ])('$name', ({ stored, offset, want }) => {
    if (stored !== null) {
      window.localStorage.setItem('kotatsu.player.commentOffsetMs', stored);
    }
    vi.stubGlobal(
      'fetch',
      vi.fn(() => new Promise<Response>(() => {})),
    );
    const { result } = renderHook(() => useRecordedJikkyo('/jikkyo.json', () => 10, true));
    render(<>{result.current.overlay}</>);

    expect(result.current.offset).toBe(offset);
    expect(canvasClock.current()).toBe(want);
  });
});
