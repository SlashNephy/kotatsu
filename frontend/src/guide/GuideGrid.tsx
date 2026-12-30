import {
  ActionIcon,
  Anchor,
  Box,
  Group,
  Text,
  Tooltip,
  UnstyledButton,
  VisuallyHidden,
} from '@mantine/core';
import { Link } from '@tanstack/react-router';
import { useVirtualizer } from '@tanstack/react-virtual';
import {
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { BellRing, CalendarRange, CircleDot } from 'lucide-react';

import classes from './GuideGrid.module.css';
import { densities, genreBackground, useGuideAppearance, type GuideAppearance } from './appearance';
import { fitText, titleHeight, type CellText } from './cellText';
import {
  gridHeight,
  layoutColumn,
  minProgramHeight,
  stackedBoxes,
  minuteHeightOf,
  renderedIndexes,
  timeScale,
  timeToY,
  visibleRange,
  yToTime,
  type ColumnLayout,
  type GuideWindow,
  type Box as ProgramBox,
} from './layout';
import { guideHour, guideTime } from './hourNotation';
import { isArrowKey, moveFocus } from './navigation';
import { ServiceLabel } from './ServiceLabel';
import { useDragScroll } from './useDragScroll';
import { useTranslation } from 'react-i18next';

import { ProgramTitle, splitProgramMarks, toHalfWidth } from '../futon';

// GuideProgram は、番組表の枠に出す番組。
export type GuideProgram = {
  id: string;
  startAt: number;
  endAt: number;
  // labelAt は、枠に書く開始の時刻。省くと startAt を書く。
  // 1 つのチャンネルの番組表は、番組を今日の放送日へずらして置くので、元の開始時刻を渡す (#2337)。
  labelAt?: number;
  // labelEndAt は、説明に入れる終了の時刻。省くと endAt を使う。labelAt と同じ理由で、ずらす前の終了時刻を渡す (#2560)。
  labelEndAt?: number;
  endUndecided: boolean;
  name: string;
  // genre は、番組の最初のジャンル。枠の色を決める。
  genre: GuideGenre | undefined;
  // shared は、サブチャンネルで、元のサービスと同じ番組を流していること。枠を薄くし、番組名を出さない。
  shared: boolean;
  // reserved は、有効な録画予約があること。枠を赤で囲み、ボタンの説明にも入れる。
  reserved: boolean;
  // watchReserved は、ログイン中のユーザーが視聴予約したこと。時刻の前にベルのマークを出す (設計書 4.8)。
  watchReserved: boolean;
  // recorded は、番組の録画があること (#1278)。時刻の前に録画のマークを出す。
  recorded: boolean;
};

// GuideGenre は、番組のジャンルの大分類と中分類。
export type GuideGenre = { readonly lv1: number; readonly lv2: number };

// GuideColumn は、番組表の 1 カラム (1 つのサービス)。programs は開始時刻の順に並べる。
export type GuideColumn = {
  id: string;
  name: string;
  // logoUrl は、サービスのロゴの URL のパス。ロゴがなければ null。
  logoUrl: string | null;
  programs: GuideProgram[];
  // receivedUntil は、このカラムの EPG が届いている時刻。これより後は、このカラムだけ、まだ届いていないと案内する。
  // カラムごとに届いている時刻が違うとき (1 つのチャンネルの番組表) に使う。省くと、カラムでは案内しない。
  receivedUntil?: number;
};

type Props = {
  window: GuideWindow;
  columns: GuideColumn[];
  // now は、いまの時刻。時間帯に入っていれば、線を描く。
  now: number;
  // receivedUntil は、番組表が届いている時刻。これより後は、まだ届いていないと案内する。省くと、案内しない。
  receivedUntil?: number;
  // columnsKey は、カラムの選び方 (種別と番組表ビュー) を表す値。変えると、見ていた時刻を上端に保つよう、スクロールの位置を合わせ直す。
  // 番組を読み直しただけでは変えない。
  columnsKey?: string;
  // scrollKey を変えると、日付が同じでも、scrollTime へスクロールし直す。
  scrollKey?: number;
  // scrollProgram は、scrollTime へスクロールするときに、横にも見えるようにする番組の ID。その番組のカラムを左端に寄せる。
  scrollProgram?: string | undefined;
  // scrollTime は、日付を変えたとき (と最初) に、上の方に出す時刻。null なら、それまで見ていた時間帯のままにする。
  scrollTime: number | null;
  // extendedHours は、深夜を 24 時以降 (28 時間表記) で表すかどうか (#486)。
  extendedHours?: boolean;
  // renderHeader は、カラムの見出し。省くと、サービス名 (押すとライブ視聴) と、そのチャンネルの1週間の番組表へのリンクを出す。
  renderHeader?: (column: GuideColumn) => ReactNode;
  onSelect: (programId: string) => void;
};

const axisWidth = 44;
// lastColumnLine は、最後のカラムの右の罫線。カラムの左の罫線と同じ線を、番組表の右の外に影で描く。
// カラムが少なく右に余白があるときに見え、横にスクロールできるときは、外枠の内側で切れて、外枠の線と重ならない。
// 影は、スクロールできる範囲を広げない。
const lastColumnLine = '1px 0 0 var(--mantine-color-default-border)';
const headerHeight = 36;
// overscanPixels は、見えている範囲の上下に、余分に描く高さ。速くスクロールしても、空白が見えにくくする。
const overscanPixels = 600;

// GuideGrid は、横にサービス、縦に時刻を並べた番組表。
// サービスの数と番組の数が多くても滑らかに動くよう、横はサービスのカラムを、縦はカラムの中の番組を、見えている範囲だけ描く。
export function GuideGrid({
  window: day,
  columns,
  now,
  receivedUntil,
  columnsKey,
  scrollKey,
  scrollProgram,
  scrollTime,
  extendedHours = false,
  renderHeader,
  onSelect,
}: Props) {
  // チャンネルの幅と 1 分の高さは、端末ごとの密度の設定に従う (#483)。
  const [appearance] = useGuideAppearance();
  const { columnWidth, minuteHeight } = densities[appearance.density];
  const scroller = useRef<HTMLDivElement>(null);
  // マウスでドラッグして、番組表を動かせるようにする (#698)。
  useDragScroll(scroller);
  const [viewport, setViewport] = useState({ top: 0, height: 800 });
  // focused は、フォーカスのある番組と、そのカラム。スクロールで見えている範囲を出ても、この番組のボタンは描き続ける (#2560)。
  // ボタンが DOM から外れると、フォーカスが body に移り、どこまで見ていたかが分からなくなるためである。
  const [focused, setFocused] = useState<{ column: string; program: string } | null>(null);
  // pendingFocus は、矢印キーで移る先の番組の ID。その番組を描いた後に、フォーカスを移す。
  const pendingFocus = useRef<string | null>(null);
  // anchor は、左右のキーで移ってきた番組の ID と、たどっている時刻。左右に続けて移る間は、移った先の番組の開始でなく、
  // 最初の番組の時刻で隣のカラムの番組を探す。開始の時刻が違う番組を通っても、同じ時刻をたどるためである。
  const anchor = useRef<{ program: string; time: number } | null>(null);
  useEffect(() => {
    const id = pendingFocus.current;
    if (id === null || focused?.program !== id) {
      return;
    }
    pendingFocus.current = null;
    scroller.current?.querySelector<HTMLElement>(`[data-program-id="${CSS.escape(id)}"]`)?.focus();
  }, [focused]);
  // カラムの番組の配置は、番組かチャンネルの幅が変わったときだけ計算し直す。
  // 短い番組の枠に要る高さは、番組名の行の数で決まるので、チャンネルの幅が変わったときも計算し直す (#3256)。
  const layouts = useMemo(
    () =>
      columns.map((column) =>
        layoutColumn(column.programs, (i, laneCount) => {
          const program = column.programs[i]!;

          return program.shared
            ? minProgramHeight
            : titleHeight(cellText(program), columnWidth / laneCount);
        }),
      ),
    [columns, columnWidth],
  );
  // 短い番組がある時間だけ高くした目盛り。番組表の位置は、すべてこれで計算する。
  const window = useMemo(
    () =>
      timeScale(
        { ...day, minuteHeight },
        columns.map((column, i) => ({ programs: column.programs, layout: layouts[i]! })),
      ),
    [day, columns, layouts, minuteHeight],
  );
  // windowRef は、画面に出している目盛り。番組を読み直しても、スクロールの位置は動かさないので、効果の依存には入れない。
  // 描いている途中の目盛りを前のスクロールの位置と組み合わせないよう、画面に反映した後で、下の effect で変える。
  const windowRef = useRef(window);
  // topOffset は、スクロールの上端の時刻の、その日の始まりからの経過時間。日付、種別、番組表ビューを変えたときに、同じ時間帯を出すのに使う。
  const topOffset = useRef<number | null>(null);

  // TanStack Virtual の useVirtualizer は React Compiler が最適化できないので、このコンポーネントは最適化の対象から外れる (#2626)。
  // oxlint-disable-next-line react/incompatible-library -- カラムの仮想化に使っていて、替えのライブラリがないため
  const virtualizer = useVirtualizer({
    horizontal: true,
    count: columns.length,
    getScrollElement: () => scroller.current,
    estimateSize: () => columnWidth,
    overscan: 2,
  });
  // 密度を変えたら、カラムの幅を計測し直す。
  useEffect(() => {
    virtualizer.measure();
  }, [virtualizer, columnWidth]);

  // 縦のスクロールの位置を、描く番組を決めるために追う。描画は、フレームごとに 1 回にまとめる。
  useEffect(() => {
    const element = scroller.current;
    if (element === null) {
      return;
    }
    let frame = 0;
    const update = () => {
      frame = 0;
      topOffset.current = yToTime(windowRef.current, element.scrollTop) - windowRef.current.from;
      setViewport({ top: element.scrollTop, height: element.clientHeight });
    };
    const onScroll = () => {
      if (frame === 0) {
        frame = requestAnimationFrame(update);
      }
    };
    update();
    element.addEventListener('scroll', onScroll, { passive: true });
    const observer = new ResizeObserver(onScroll);
    observer.observe(element);

    return () => {
      element.removeEventListener('scroll', onScroll);
      observer.disconnect();
      cancelAnimationFrame(frame);
    };
  }, []);

  // keepTopTime は、それまで見ていた時間帯 (その日の始まりからの経過時間) を、今の目盛りでも上端に出す。
  // 目盛りは、出す番組によって伸び方が違うので、位置ではなく時刻で合わせる。
  const keepTopTime = useEffectEvent(() => {
    const element = scroller.current;
    const shown = windowRef.current;
    if (element === null || topOffset.current === null) {
      return;
    }
    // スクロールのイベントが届く前に切り替わることがあるので、控えた時刻ではなく、今の位置から読む。
    // ただし、新しい番組表が短いと、ブラウザが位置を下端に縮めているので、そのときは控えた時刻を使う。
    // scrollTop は小数を持ち、高さは整数に丸めた値なので、下端かどうかは 1px の差を許して判定する。
    const noted = timeToY(shown, shown.from + topOffset.current);
    const clamped =
      noted > element.scrollTop &&
      element.scrollTop >= element.scrollHeight - element.clientHeight - 1;
    const offset = clamped ? topOffset.current : yToTime(shown, element.scrollTop) - shown.from;
    element.scrollTop = timeToY(window, window.from + offset);
    topOffset.current = offset;
    windowRef.current = window;
  });
  // 種別や番組表ビューを変えたときに合わせる。日付や scrollKey も同時に変えたら、scrollTime を優先するよう、下の effect より先に置く。
  // useEffect では、合わせる前にスクロールのイベントが届き、新しい目盛りと前の位置の組から、見ていた時刻を誤って読むことがある。
  useLayoutEffect(() => {
    keepTopTime();
  }, [columnsKey]);

  // 最初と、日付や scrollKey を変えたときに、scrollTime が上の方に来るようにスクロールする。
  // scrollTime がなければ、それまで見ていた時間帯を、新しい日でも上端に出す。
  // scrollToTarget は、今の scrollTime と番組とカラムで、スクロールの位置を決める。
  // 日付や scrollKey を変えたときだけ動かすので、effect の依存に入れずに、最新の値を読む (#2626)。
  const scrollToTarget = useEffectEvent(() => {
    const element = scroller.current;
    if (element === null) {
      return;
    }
    const time = scrollTime;
    if (time !== null) {
      element.scrollTop = Math.max(timeToY(window, time) - 60 * minuteHeightOf(window) * 0.5, 0);
      // カラムは同じ幅で並ぶので、番組のカラムの番号から横の位置が決まる。
      const programId = scrollProgram;
      const index =
        programId === undefined
          ? -1
          : columns.findIndex((column) =>
              column.programs.some((program) => program.id === programId),
            );
      if (index >= 0) {
        element.scrollLeft = index * columnWidth;
      }
    } else {
      keepTopTime();
    }
  });
  useLayoutEffect(() => {
    scrollToTarget();
  }, [day.from, scrollKey]);
  // 目盛りが変わったときと、上の effect でスクロールしたときに、上端の時刻を控え直す。
  // スクロールのイベントを待つと、動いた先の番組のない画面を 1 度出すことがあるので、描く範囲もここで合わせる。
  useLayoutEffect(() => {
    windowRef.current = window;
    const element = scroller.current;
    if (element !== null) {
      const { scrollTop: top, clientHeight: height } = element;
      topOffset.current = yToTime(window, top) - window.from;
      setViewport((shown) =>
        shown.top === top && shown.height === height ? shown : { top, height },
      );
    }
  }, [window, columnsKey, day.from, scrollKey]);

  const visibleFrom = yToTime(window, viewport.top - overscanPixels);
  const visibleTo = yToTime(window, viewport.top + viewport.height + overscanPixels);
  const height = gridHeight(window);
  const hours = useMemo(() => {
    const list: number[] = [];
    for (let t = window.from; t < window.to; t += 3_600_000) {
      list.push(t);
    }

    return list;
  }, [window]);
  const columnBoxes = useMemo(
    () => columns.map((column, i) => stackedBoxes(window, column.programs, layouts[i]!)),
    [columns, layouts, window],
  );
  const totalWidth = axisWidth + virtualizer.getTotalSize();
  // 番組を描くカラム。横の仮想化で外れても、フォーカスのある番組のカラムは足す。
  // カラムは同じ幅で並ぶので、位置はカラムの番号から決まる。DOM の順が Tab の順になるので、番号の順に並べる。
  const programColumns = virtualizer
    .getVirtualItems()
    .map((item) => ({ index: item.index, start: item.start, size: item.size, visible: true }));
  const focusedColumn =
    focused === null ? -1 : columns.findIndex((column) => column.id === focused.column);
  if (focusedColumn >= 0 && programColumns.every((item) => item.index !== focusedColumn)) {
    programColumns.push({
      index: focusedColumn,
      start: focusedColumn * columnWidth,
      size: columnWidth,
      visible: false,
    });
    programColumns.sort((a, b) => a.index - b.index);
  }
  const nowY = now >= window.from && now < window.to ? timeToY(window, now) : undefined;
  const receivedY =
    receivedUntil !== undefined && receivedUntil < window.to
      ? timeToY(window, Math.max(receivedUntil, window.from))
      : undefined;

  return (
    <Box
      ref={scroller}
      data-testid="guide-scroller"
      // 冬の雪 (SeasonalOverlay) を、番組表の枠の上に積もらせる。
      data-snow-ledge
      style={{
        overflow: 'auto',
        // 高さは、置く側の枠 (GuidePage.module.css) で決める。
        height: '100%',
        border: '1px solid var(--mantine-color-default-border)',
        borderRadius: 'var(--mantine-radius-md)',
        overscrollBehavior: 'contain',
      }}
    >
      <Box
        style={{
          position: 'sticky',
          top: 0,
          zIndex: 3,
          width: totalWidth,
          height: headerHeight,
          background: 'var(--mantine-color-body)',
          borderBottom: '1px solid var(--mantine-color-default-border)',
          boxShadow: lastColumnLine,
        }}
      >
        <Box
          style={{
            position: 'sticky',
            left: 0,
            zIndex: 4,
            width: axisWidth,
            height: headerHeight,
            background: 'var(--mantine-color-body)',
          }}
        />
        {virtualizer.getVirtualItems().map((item) => (
          <Box
            key={item.key}
            style={{
              position: 'absolute',
              top: 0,
              left: axisWidth + item.start,
              width: item.size,
              height: headerHeight,
              borderLeft: '1px solid var(--mantine-color-default-border)',
            }}
          >
            {renderHeader === undefined ? (
              <ServiceHeader column={columns[item.index]!} />
            ) : (
              renderHeader(columns[item.index]!)
            )}
          </Box>
        ))}
      </Box>
      <Box
        style={{ position: 'relative', width: totalWidth, height, boxShadow: lastColumnLine }}
        onBlur={(event) => {
          // ほかの番組へ移るときは、移った先の onFocus で置き換える。
          // ウィンドウがフォーカスを失っただけのとき (activeElement は番組のまま) は、戻ったときのために残す。
          const next = event.relatedTarget;
          if (
            document.activeElement !== event.target &&
            !(next instanceof HTMLElement && next.dataset['programId'] !== undefined)
          ) {
            setFocused(null);
            anchor.current = null;
          }
        }}
        onKeyDown={(event) => {
          // 矢印キーで、番組から番組へフォーカスを移す (#2560)。修飾キーを押しているときと、番組にフォーカスがないときは、
          // ブラウザに任せる。PageUp、PageDown、Home、End は、番組表のスクロールのままにする。
          if (
            !isArrowKey(event.key) ||
            event.altKey ||
            event.ctrlKey ||
            event.metaKey ||
            event.shiftKey ||
            focused === null ||
            !(event.target instanceof HTMLElement) ||
            event.target.dataset['programId'] !== focused.program
          ) {
            return;
          }
          const column = columns.findIndex((candidate) => candidate.id === focused.column);
          const program =
            column < 0
              ? -1
              : columns[column]!.programs.findIndex(
                  (candidate) => candidate.id === focused.program,
                );
          if (program < 0) {
            return;
          }
          // 移る先がない端でも、矢印キーで番組表をスクロールさせない。フォーカスのある番組が、見えている範囲を出ないようにする。
          event.preventDefault();
          const current = columns[column]!.programs[program]!;
          // 前の日から続く番組は、番組表の始まりの時刻で隣のカラムを探す。
          const time =
            anchor.current?.program === current.id
              ? anchor.current.time
              : Math.max(current.startAt, window.from);
          const target = moveFocus(
            columns.map((candidate, i) => ({
              programs: candidate.programs,
              layout: layouts[i]!,
            })),
            { column, program },
            time,
            event.key,
          );
          if (target === null) {
            return;
          }
          const next = columns[target.column]!.programs[target.program]!;
          anchor.current =
            event.key === 'ArrowLeft' || event.key === 'ArrowRight'
              ? { program: next.id, time }
              : null;
          pendingFocus.current = next.id;
          setFocused({ column: columns[target.column]!.id, program: next.id });
        }}
      >
        <Box
          style={{
            position: 'sticky',
            left: 0,
            zIndex: 2,
            width: axisWidth,
            height,
            background: 'var(--mantine-color-body)',
            borderRight: '1px solid var(--mantine-color-default-border)',
          }}
        >
          {hours.map((hour) => (
            <Text
              key={hour}
              size="xs"
              c="dimmed"
              ta="center"
              // 正時の位置に線を引き、時刻の数字はその線の下に置く。
              style={{
                position: 'absolute',
                top: timeToY(window, hour),
                width: axisWidth,
                paddingTop: 2,
                borderTop: '1px solid var(--mantine-color-default-border)',
              }}
            >
              {String(guideHour(hour, extendedHours)).padStart(2, '0')}
            </Text>
          ))}
        </Box>
        {programColumns.map((item) => (
          <GuideColumnView
            key={item.index}
            column={columns[item.index]!}
            layout={layouts[item.index]!}
            boxes={columnBoxes[item.index]!}
            left={axisWidth + item.start}
            width={item.size}
            height={height}
            // 横の仮想化で外れたカラムでは、フォーカスのある番組とその前後だけを描く。
            visibleFrom={item.visible ? visibleFrom : 0}
            visibleTo={item.visible ? visibleTo : 0}
            focusedProgram={item.index === focusedColumn ? focused?.program : undefined}
            extendedHours={extendedHours}
            appearance={appearance}
            onSelect={onSelect}
            onFocusProgram={(program) => {
              // 左右のキーで移ってきた番組のほかにフォーカスが移ったら (Tab、クリック、上下のキー)、たどっている時刻を忘れる。
              if (anchor.current?.program !== program) {
                anchor.current = null;
              }
              setFocused({ column: columns[item.index]!.id, program });
            }}
          />
        ))}
        {virtualizer.getVirtualItems().map((item) => {
          const until = columns[item.index]!.receivedUntil;
          if (until === undefined || until >= window.to) {
            return null;
          }
          const top = timeToY(window, Math.max(until, window.from));

          // カラムごとに届いている時刻が違うとき (1 つのチャンネルの番組表で、日ごとのカラム) は、カラムごとに塗る。
          return (
            <NotReceived
              key={`not-received-${item.key}`}
              top={top}
              left={axisWidth + item.start}
              width={item.size}
              height={height - top}
            />
          );
        })}
        {receivedY !== undefined && (
          // まだ届いていない時間帯は、斜線で塗り、横にスクロールしても見える位置に案内を出す。
          <NotReceived
            top={receivedY}
            left={axisWidth}
            width={totalWidth - axisWidth}
            height={height - receivedY}
            stickyLeft
          />
        )}
        {nowY !== undefined && (
          <Box
            aria-hidden
            style={{
              position: 'absolute',
              top: nowY,
              left: axisWidth,
              width: totalWidth - axisWidth,
              height: 2,
              zIndex: 1,
              background: 'var(--mantine-color-red-6)',
              pointerEvents: 'none',
            }}
          />
        )}
      </Box>
    </Box>
  );
}

// NotReceived は、まだ EPG が届いていない時間帯。斜線で塗り、縦にスクロールしても見える位置に案内を出す。
// stickyLeft は、横にスクロールしても案内を見える位置に置くかどうか。すべてのカラムにまたがって塗るときに使う。
function NotReceived({
  top,
  left,
  width,
  height,
  stickyLeft = false,
}: {
  top: number;
  left: number;
  width: number;
  height: number;
  stickyLeft?: boolean;
}) {
  const { t } = useTranslation();

  return (
    <Box
      style={{
        position: 'absolute',
        top,
        left,
        width,
        height,
        borderTop: '1px dashed var(--mantine-color-default-border)',
        background:
          'repeating-linear-gradient(135deg, transparent 0 8px, var(--mantine-color-default-hover) 8px 16px)',
      }}
    >
      <Text
        size="sm"
        c="dimmed"
        style={{
          position: 'sticky',
          top: headerHeight + 16,
          left: stickyLeft ? axisWidth + 16 : undefined,
          display: 'inline-block',
          maxWidth: 'calc(100% - 16px)',
          marginTop: 16,
          marginLeft: stickyLeft ? 16 : 8,
          paddingInline: 8,
          paddingBlock: 4,
          borderRadius: 'var(--mantine-radius-sm)',
          background: 'var(--mantine-color-body)',
        }}
      >
        {t('guide.notReceived')}
      </Text>
    </Box>
  );
}

// cellText は、番組の枠の中に描くものを返す。
function cellText(program: GuideProgram): CellText {
  const { name, marks } = splitProgramMarks(program.name);

  return {
    title: toHalfWidth(name),
    marks,
    icons: Number(program.watchReserved) + Number(program.recorded),
  };
}

type ColumnProps = {
  column: GuideColumn;
  layout: ColumnLayout;
  boxes: ProgramBox[];
  left: number;
  width: number;
  height: number;
  visibleFrom: number;
  visibleTo: number;
  // focusedProgram は、このカラムにある、フォーカスのある番組の ID。見えている範囲を出ても描く。
  focusedProgram: string | undefined;
  extendedHours: boolean;
  appearance: GuideAppearance;
  onSelect: (programId: string) => void;
  onFocusProgram: (programId: string) => void;
};

function GuideColumnView({
  column,
  layout,
  boxes,
  left,
  width,
  height,
  visibleFrom,
  visibleTo,
  focusedProgram,
  extendedHours,
  appearance,
  onSelect,
  onFocusProgram,
}: ColumnProps) {
  const { t } = useTranslation();
  const indexes = renderedIndexes(
    visibleRange(column.programs, layout, visibleFrom, visibleTo),
    focusedProgram === undefined
      ? -1
      : column.programs.findIndex((program) => program.id === focusedProgram),
    column.programs.length,
  );

  return (
    // カラムの番組を、局 (1 つのチャンネルの番組表では日付) の名前を付けたグループにまとめる (#2560)。
    // 番組のボタンの名前には局と日付を入れず、どのカラムの番組かは、このグループの名前で伝える。
    // 見出しは、横の仮想化で外れると描かないので、aria-labelledby で結ばず、名前を直に付ける。
    <div
      role="group"
      aria-label={toHalfWidth(column.name)}
      style={{ position: 'absolute', top: 0, left, width, height }}
    >
      {indexes.map((index) => {
        const program = column.programs[index]!;
        const box = boxes[index]!;
        // 重なる番組は、カラムの幅を分けて横に並べる。
        const laneWidth = width / layout.laneCounts[index]!;
        // 枠に収まらない番組名は、文字の途中で切らずに省略し、後ろのマークは読み上げにだけ残す (#3256)。
        const text = cellText(program);
        const fit = fitText(text, laneWidth, box.height);
        const hidesMarks = text.marks.length > 0 && !fit.marks;
        // 説明には、終了の時刻と、録画予約してあることを入れる。開始の時刻と番組名は、ボタンの名前 (中の文字) にある。
        // メインチャンネルと同じ番組は、中に文字を描かないので、開始の時刻と「同じ番組」の文言を名前にする。
        const sharedName = program.shared
          ? t('guide.sharedProgram', { name: toHalfWidth(splitProgramMarks(program.name).name) })
          : undefined;
        const end = program.endUndecided
          ? t('guide.detail.endUndecided')
          : t('guide.program.until', {
              time: guideTime(program.labelEndAt ?? program.endAt, extendedHours),
            });

        return (
          <UnstyledButton
            key={program.id}
            data-program-id={program.id}
            data-reserved={program.reserved ? '' : undefined}
            className={classes.program}
            onClick={() => onSelect(program.id)}
            onFocus={() => onFocusProgram(program.id)}
            aria-label={
              sharedName === undefined
                ? undefined
                : `${guideTime(program.labelAt ?? program.startAt, extendedHours)} ${sharedName}`
            }
            aria-description={program.reserved ? t('guide.program.reserved', { end }) : end}
            title={sharedName ?? toHalfWidth(splitProgramMarks(program.name).name)}
            style={{
              position: 'absolute',
              top: box.top,
              left: laneWidth * layout.lanes[index]!,
              width: laneWidth,
              height: box.height,
              overflow: 'hidden',
              // Tab でフォーカスが移ってスクロールするときに、上と左に貼り付く見出しと時刻の軸の下に隠れないようにする。
              scrollMarginTop: headerHeight,
              scrollMarginLeft: axisWidth,
              // ボタンは、内容を縦の中央に寄せるので、上に詰める。
              display: 'flex',
              alignItems: 'flex-start',
              padding: '2px 6px',
              background: program.shared
                ? 'transparent'
                : genreBackground(appearance, program.genre),
              borderLeft: '1px solid var(--mantine-color-default-border)',
              borderBottom: '1px solid var(--mantine-color-default-border)',
              // 録画予約した番組は、枠の内側を赤で囲む。
              boxShadow: program.reserved
                ? 'inset 0 0 0 2px var(--mantine-color-red-6)'
                : undefined,
              fontSize: 'var(--mantine-font-size-xs)',
              lineHeight: 1.35,
              // 切れ目のない英字の番組名も、枠の幅で折り返す (#2967)。
              overflowWrap: 'anywhere',
            }}
          >
            {!program.shared && (
              <Text span inherit lineClamp={fit.lines}>
                {program.watchReserved && (
                  <BellRing
                    size={11}
                    role="img"
                    aria-label={t('watch.reserved')}
                    style={{
                      marginRight: 2,
                      verticalAlign: '-1px',
                      color: 'var(--mantine-color-anchor)',
                    }}
                  />
                )}
                {program.recorded && (
                  <CircleDot
                    size={11}
                    role="img"
                    aria-label={t('guide.recorded')}
                    style={{
                      marginRight: 2,
                      verticalAlign: '-1px',
                      color: 'var(--mantine-color-red-7)',
                    }}
                  />
                )}
                <Text span size="xs" fw={700} mr={4}>
                  {guideTime(program.labelAt ?? program.startAt, extendedHours)}
                </Text>
                {hidesMarks ? text.title : <ProgramTitle name={program.name} />}
              </Text>
            )}
            {!program.shared && hidesMarks && (
              <VisuallyHidden component="span">{` ${text.marks.join(' ')}`}</VisuallyHidden>
            )}
          </UnstyledButton>
        );
      })}
    </div>
  );
}

// ServiceHeader は、サービスのカラムの見出し。サービス名を押すとライブ視聴を開き、右のボタンでそのチャンネルの1週間の番組表を開く (#482)。
function ServiceHeader({ column }: { column: GuideColumn }) {
  const { t } = useTranslation();
  const name = toHalfWidth(column.name);

  return (
    <Group
      gap={0}
      wrap="nowrap"
      h={headerHeight}
      className={classes.serviceHeader}
      data-testid="guide-service-header"
    >
      <Anchor
        size="sm"
        fw={700}
        truncate
        c="inherit"
        underline="hover"
        title={t('guide.watchLive', { name })}
        renderRoot={(props) => (
          <Link {...props} to="/play/live/$serviceId" params={{ serviceId: column.id }} />
        )}
        style={{ flex: 1, minWidth: 0, lineHeight: `${headerHeight}px`, paddingInline: 6 }}
      >
        <ServiceLabel name={column.name} logoUrl={column.logoUrl} logoHeight="24px" />
      </Anchor>
      <Tooltip label={t('guide.channelWeek', { name })}>
        <ActionIcon
          variant="subtle"
          color="gray"
          size="sm"
          mr={4}
          className={classes.headerAction}
          aria-label={t('guide.channelWeek', { name })}
          renderRoot={(props) => (
            <Link {...props} to="/guide/channel/$serviceId" params={{ serviceId: column.id }} />
          )}
        >
          <CalendarRange size={14} aria-hidden />
        </ActionIcon>
      </Tooltip>
    </Group>
  );
}
