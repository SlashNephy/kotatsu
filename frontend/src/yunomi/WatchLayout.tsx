import { Anchor, Group, Stack, Text, Title } from '@mantine/core';
import { useEffect, useRef, useState, type MouseEvent, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

import { LinkifiedText, toHalfWidth, useNow, useTimeZone, zonedFormat } from '../futon';
import { ServiceLabel } from '../guide/ServiceLabel';
import { useWatchMini } from './WatchHost';
import classes from './WatchLayout.module.css';

const dateTimeFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});
// 今年でない番組は、年も書く。
const yearDateTimeFormat = zonedFormat({
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});
const yearFormat = zonedFormat({ year: 'numeric' });
const timeFormat = zonedFormat({
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// BroadcastTime は、番組の放送の時間。endUndecided なら、終了時刻の代わりに未定と書く。
export type BroadcastTime = { startAt: string; endAt: string; endUndecided?: boolean };

type Props = {
  player: ReactNode;
  // info は、映像の下に置く番組の情報と、映像に付く操作 (字幕の履歴など)。
  info: ReactNode;
  // panel は、右のカラムの先頭に置く枠 (実況のコメントの一覧、字幕の履歴、再生の情報)。広い画面では映像と同じ高さにする。
  panel: ReactNode | null;
  // side は、右のカラムの panel の下に置く内容 (ほかの局や、同じルールの録画の一覧)。
  // panel も side もなければ null にし、映像を本文の幅いっぱいに広げる。
  side: ReactNode | null;
};

// WatchLayout は、ライブ視聴と録画の再生の画面の並び。YouTube と同じく、映像の下に番組の情報を、右のカラムに実況と一覧を置く。
// 広い画面では右のカラムの枠 (panel) を映像の横に映像と同じ高さで置き、一覧 (side) をその下に続ける。
// 狭い画面では、右のカラムの内容を、番組の情報の下に並べる。
// 小さなプレイヤー (#1602) では、映像だけを出す。映像の位置は変えず、プレイヤーを作り直さない。
// WatchPage は、視聴の画面の全体。header (パンくずなど) を、中の WatchLayout と同じ幅にして、映像の左端にそろえる。
// 読み込み中やエラーで WatchLayout がない間は、header を本文の幅で置く。
export function WatchPage({ header, children }: { header?: ReactNode; children: ReactNode }) {
  return (
    <div className={classes.page}>
      {header !== undefined && <div className={classes.pageHeader}>{header}</div>}
      {children}
    </div>
  );
}

// wideQuery は、右のカラムを映像の横に置く画面の幅 (WatchLayout.module.css と同じ)。
const wideQuery = '(min-width: 62em)';
// inScrollable は、target から root までの間に、内容がはみ出してスクロールできる要素があるかを返す。
// Mantine の ScrollArea のほか、overflow で縦にスクロールする要素 (未登録の外字の一覧など) も含める。
function inScrollable(target: EventTarget | null, root: Element): boolean {
  for (
    let node = target instanceof Element ? target : null;
    node !== null && node !== root;
    node = node.parentElement
  ) {
    const overflow = getComputedStyle(node).overflowY;
    if ((overflow === 'auto' || overflow === 'scroll') && node.scrollHeight > node.clientHeight) {
      return true;
    }
  }

  return false;
}

export function WatchLayout({ player, info, panel, side }: Props) {
  const mini = useWatchMini();
  const panelRef = useRef<HTMLDivElement>(null);
  const panelShown = !mini && panel !== null;
  // 映像の横に置いた枠の上でホイールを回しても、ページをスクロールさせない。枠の中の一覧は CSS で止めているので、
  // 見出しや投稿の欄のように一覧の外を回したときだけ止める。狭い画面では枠をページの中に並べるので、止めない。
  // React の onWheel は preventDefault できないので、passive でないリスナーを付ける。
  useEffect(() => {
    const element = panelRef.current;
    if (element === null) {
      return;
    }
    const wide = window.matchMedia(wideQuery);
    const onWheel = (event: WheelEvent) => {
      if (!wide.matches || element.parentElement?.hasAttribute('data-side') !== true) {
        return;
      }
      // ピンチでの拡大 (ctrlKey の付いたホイール) は止めない。
      if (event.ctrlKey || inScrollable(event.target, element)) {
        return;
      }
      event.preventDefault();
    };
    element.addEventListener('wheel', onWheel, { passive: false });

    return () => element.removeEventListener('wheel', onWheel);
  }, [panelShown]);

  return (
    <div
      className={classes.layout}
      data-side={(panel === null && side === null) || mini ? undefined : true}
      data-mini={mini || undefined}
    >
      <div className={classes.player}>{player}</div>
      {!mini && (
        <Stack gap="xs" className={classes.info}>
          {info}
        </Stack>
      )}
      {panelShown && (
        <div ref={panelRef} className={classes.panel}>
          {panel}
        </div>
      )}
      {!mini && side !== null && (
        <Stack gap="md" className={classes.side}>
          {side}
        </Stack>
      )}
    </div>
  );
}

type HeadingProps = {
  // title は、番組名。見出しにする。
  title: ReactNode;
  serviceName: string;
  serviceLogoUrl: string | null | undefined;
  // time は、放送の時間。サービスの名前に続けて出す。番組が分からなければ null。
  time: BroadcastTime | null;
  // actions は、サービスの行の右端に並べる操作。
  actions?: ReactNode;
};

// WatchHeading は、映像のすぐ下に置く、番組名とサービスの行。
export function WatchHeading({ title, serviceName, serviceLogoUrl, time, actions }: HeadingProps) {
  const { t } = useTranslation();
  const zone = useTimeZone();
  // 今年の放送なら年を省く。年が変わっても出し直せるよう、今の時刻は 1 分ごとに進める (#2626)。
  const now = useNow(60_000);
  const range = (time: BroadcastTime) => {
    const startAt = Date.parse(time.startAt);
    const sameYear = yearFormat.format(startAt, zone) === yearFormat.format(now, zone);

    return t('range', {
      from: (sameYear ? dateTimeFormat : yearDateTimeFormat).format(startAt, zone),
      to: time.endUndecided
        ? t('live.overlay.endUndecided')
        : timeFormat.format(Date.parse(time.endAt), zone),
    });
  };

  return (
    <Stack gap={4}>
      <Title order={2} size="h3">
        {title}
      </Title>
      <Group justify="space-between" wrap="nowrap" gap="xs">
        <Group gap="xs" wrap="wrap" style={{ minWidth: 0 }}>
          <Text size="sm" fw={500}>
            <ServiceLabel name={serviceName} logoUrl={serviceLogoUrl} />
          </Text>
          {time !== null && (
            <Text size="sm" c="dimmed">
              {range(time)}
            </Text>
          )}
        </Group>
        {actions !== undefined && (
          <Group gap="xs" wrap="nowrap">
            {actions}
          </Group>
        )}
      </Group>
    </Stack>
  );
}

// watchCommentsHeight は、右のカラムの枠に置く一覧の高さ。狭い画面では決まった高さで、広い画面では枠の残りの高さいっぱい。
export const watchCommentsHeight = 'var(--watch-comments-height)';

// descriptionLines は、番組の説明を畳んでおく行の数。長ければ「もっと見る」で開く。
const descriptionLines = 3;

// WatchDescription は、番組名とサービスの行の下に置く、番組の説明 (#1266)。空なら何も出さない。
// extended (番組の詳細。番組表の詳細と同じ見出しと本文の組) があれば、開いたときに説明の後に続ける (#1646)。
// header と footer は、説明の上と下に、畳んでいる間も出す、再生元ごとの情報 (ライブラリのファイルの場所や字幕の状態など。#2835)。説明が空でも出す。
// 畳んでいる間は説明 (なければ番組の詳細の最初の組) を行の数で切る。高さで切ると、見出しや段落の間の余白の分だけ行がずれ、行の途中で切れる。
export function WatchDescription({
  text,
  extended = [],
  header,
  footer,
}: {
  text: string;
  extended?: ReadonlyArray<{ readonly heading: string; readonly text: string }>;
  header?: ReactNode;
  footer?: ReactNode;
}) {
  const { t } = useTranslation();
  const [openedByUser, setOpened] = useState(false);
  // clamped は、畳んだ本文が決めた行の数に収まらずに切れているか。
  const [clamped, setClamped] = useState(false);
  const summaryRef = useRef<HTMLParagraphElement>(null);
  const items = extended.filter((item) => item.heading.trim() !== '' || item.text.trim() !== '');
  const hasText = text.trim() !== '';
  const hasDescription = hasText || items.length > 0;
  // 読み直して説明がなくなったら、開く前の形に戻し、開く操作も出さない。
  const opened = hasDescription && openedByUser;
  // 畳んでいる間に出す組。説明があれば説明だけを、なければ番組の詳細の最初の組を出す。
  const first = hasText ? null : (items[0] ?? null);
  const rest = hasText ? items : items.slice(1);
  const summary = hasText ? text : (first?.text ?? '');
  useEffect(() => {
    const element = summaryRef.current;
    if (element === null) {
      return;
    }
    const measure = () => setClamped(element.scrollHeight > element.clientHeight + 1);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(element);

    return () => observer.disconnect();
  }, [summary, opened]);
  if (!hasDescription && header == null && footer == null) {
    return null;
  }
  const expandable = hasDescription && (rest.length > 0 || clamped);
  // 畳んでいる間はカードのどこを押しても開く。説明の中のリンクとボタンを押したときと、文字を選んだときは開かない。
  const openFromCard = (event: MouseEvent<HTMLDivElement>) => {
    if (opened || !expandable) {
      return;
    }
    if (event.target instanceof Element && event.target.closest('a, button') !== null) {
      return;
    }
    if ((window.getSelection()?.toString() ?? '') !== '') {
      return;
    }
    setOpened(true);
  };

  return (
    <Stack
      gap={4}
      align="flex-start"
      className={classes.description}
      data-expandable={!opened && expandable ? true : undefined}
      onClick={openFromCard}
    >
      {header != null && (
        <Stack gap={2} w="100%" mb={hasDescription ? 6 : 0}>
          {header}
        </Stack>
      )}
      {opened ? (
        <Stack gap="xs">
          {hasText && (
            <Text size="sm" c="dimmed" style={{ whiteSpace: 'pre-wrap' }}>
              <LinkifiedText text={toHalfWidth(text)} />
            </Text>
          )}
          {items.map((item, index) => (
            <DescriptionItem key={index} heading={item.heading} text={item.text} />
          ))}
        </Stack>
      ) : hasDescription ? (
        <Stack gap={2}>
          {first !== null && first.heading.trim() !== '' && (
            <Text size="sm" c="dimmed" fw={700}>
              {toHalfWidth(first.heading)}
            </Text>
          )}
          {summary.trim() !== '' && (
            <Text
              ref={summaryRef}
              size="sm"
              c="dimmed"
              lineClamp={descriptionLines}
              style={{ whiteSpace: 'pre-wrap' }}
            >
              <LinkifiedText text={toHalfWidth(summary)} />
            </Text>
          )}
        </Stack>
      ) : null}
      {(opened || expandable) && (
        <Anchor
          component="button"
          type="button"
          size="sm"
          aria-expanded={opened}
          onClick={() => setOpened(!opened)}
        >
          {t(opened ? 'player.description.hide' : 'player.description.show')}
        </Anchor>
      )}
      {footer != null && (
        <Stack gap="xs" w="100%" mt={hasDescription || header != null ? 6 : 0}>
          {footer}
        </Stack>
      )}
    </Stack>
  );
}

// DescriptionItem は、番組の詳細の見出しと本文の組の 1 つ。
function DescriptionItem({ heading, text }: { heading: string; text: string }) {
  return (
    <Stack gap={2}>
      {heading.trim() !== '' && (
        <Text size="sm" c="dimmed" fw={700}>
          {toHalfWidth(heading)}
        </Text>
      )}
      <Text size="sm" c="dimmed" style={{ whiteSpace: 'pre-wrap' }}>
        <LinkifiedText text={toHalfWidth(text)} />
      </Text>
    </Stack>
  );
}
