import { Badge, Box, Card, Group, Text, Tooltip } from '@mantine/core';
import { Check, Scissors, TriangleAlert, VideoOff } from 'lucide-react';
import { Link, useLocation } from '@tanstack/react-router';
import { useTranslation } from 'react-i18next';

import { ProgramTitle, useNow, type HighlightKeyword } from '../futon';
import { ServiceLabel } from '../guide/ServiceLabel';
import { RecordingPreviewThumbnail } from './RecordingPreviewThumbnail';
import type { FramePosition } from './previewFrame';
import classes from './RecordingCard.module.css';
import { recordedRatio, watchProgress } from './watchProgress';
import type { RecordingListSearch } from './listSearch';
import { RecordingStateBadge } from './RecordingStateBadge';
import { ScrambleBadge } from './ScrambleBadge';
import { recordingPosition, type Gap } from '../yunomi/position';
import { zonedFormat } from '../futon';

export type RecordingCardData = {
  id: string;
  name: string;
  startAt: string;
  endAt: string;
  state: string;
  thumbnailUrl?: string | null;
  // previewUrl は、シークバー用のプレビュー画像。サムネイルにホバーしている間、そのフレームを順に見せる。
  previewUrl?: string | null;
  // watchFrame は、前回見た位置に合うプレビュー画像のフレーム。あれば、代表画像の代わりに出す。
  watchFrame?: (FramePosition & { url: string }) | null;
  // recordedFrom、recordedUntil、gaps、watchPositionMs は、どこまで見たかを出すのに使う。録画中は recordedUntil が null。
  recordedFrom: string;
  recordedUntil?: string | null;
  gaps?: readonly Gap[];
  // Int64 は Relay の型では any になるので、受け取ってから数に直す。
  watchPositionMs?: unknown;
  // watched は、ログイン中のユーザーが視聴済みにした録画かどうか (#2183)。視聴済みなら、サムネイルにマークを出す。
  watched?: boolean | null;
  service: { name: string; logoUrl?: string | null };
  // drops、errors、scrambled は、受信の傷の数。Int64 なので、数に直して使う。
  drops?: unknown;
  errors?: unknown;
  scrambled?: unknown;
  // scrambleWarning は、スクランブルされたまま録れたという警告のマーク (#1517)。
  scrambleWarning?: boolean | null;
  // replacedProgramName は、予約した番組が別の番組に差し替わって録画されなかったときの、本来の番組名 (#2908)。あればマークを出す。
  replacedProgramName?: string | null;
  // cmDetectionNote は、CM の見分けで、いつもの見分け方で決められなかった理由 (#1508)。あればマークを出す。
  cmDetectionNote?: string | null;
  // cmVideoMissingSeconds は、CM の見分けで計測した映像の欠けの長さの合計の秒 (#1508)。
  cmVideoMissingSeconds?: number | null;
  // tags は、録画の一覧でだけ渡す。
  tags?: readonly { id: string; name: string }[];
};

// listedVideoMissingSeconds は、録画の一覧で映像の欠けのマークを出す長さ (秒、#1508)。
// 短すぎると、ほとんど気付かない一瞬の欠けにもマークが出すぎるので、録画の詳細 (1 秒) より長くする。
export const listedVideoMissingSeconds = 5;

const dateTimeFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});
// 今年でない録画は、年も書く。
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

// RecordingCard は、サムネイル付きの録画のカード。押すと、録画の詳細を開く。ホームと録画の一覧で使う。
// 行の間は、放送中の番組のカードと揃える (番組名と放送時間は 4px、サービスとの間は xs)。
// highlights は、番組名にマークを付けるキーワード (#966)。録画の検索で絞ったときに渡す。
// listSearch は、録画の一覧のクエリ。一覧から開いたときに渡し、詳細の「戻る」で同じ一覧に戻す (#2146)。
export function RecordingCard({
  recording,
  highlights = [],
  listSearch,
  aligned = false,
  onOpen,
}: {
  recording: RecordingCardData;
  highlights?: readonly HighlightKeyword[];
  listSearch?: RecordingListSearch;
  // aligned は、親のグリッドの行 (RecordingCard.module.css) に、日時まで、局名、タグの 3 行を合わせるか。
  // 横に並ぶ録画の日時の折り返しやタグの有無が違っても、局名の高さをそろえる。
  aligned?: boolean;
  // onOpen は、詳細を開くときに呼ぶ。一覧が、戻ったときにフォーカスを戻す録画を保存するのに使う (#2538)。
  onOpen?: () => void;
}) {
  const { t } = useTranslation();
  // index は、一覧の履歴の中の位置。詳細の「戻る」で、この項目へ履歴で戻れるよう渡す (#2538)。
  const index = useLocation({ select: (location) => location.state.__TSR_index });
  // 今年の録画なら年を省き、録画中の録画は録った長さを出す。どちらも今の時刻で決まるので、1 分ごとに進める (#2626)。
  const now = useNow(60_000);
  const startAt = Date.parse(recording.startAt);
  const sameYear = yearFormat.format(startAt) === yearFormat.format(now);
  const tags = recording.tags ?? [];
  const quality = {
    drops: Number(recording.drops ?? 0),
    errors: Number(recording.errors ?? 0),
    scrambled: Number(recording.scrambled ?? 0),
  };
  // スクランブルのマークを出す録画では、スクランブルの数だけを理由に警告のマークを重ねない。
  const damaged =
    quality.drops > 0 ||
    quality.errors > 0 ||
    (quality.scrambled > 0 && recording.scrambleWarning !== true);
  // 再生位置は途切れた区間を含めないので、長さからも引く。
  const duration = recordingPosition(
    recording.recordedFrom,
    recording.gaps ?? [],
    recording.recordedUntil == null ? now : Date.parse(recording.recordedUntil),
  );
  // 録画中は、どこまで見たかの代わりに、録った割合を赤いバーで示す。
  const progress =
    recording.state === 'RECORDING'
      ? recordedRatio(recording.startAt, recording.endAt, now)
      : watchProgress(
          recording.watchPositionMs == null ? null : Number(recording.watchPositionMs),
          duration,
        );

  return (
    <Card
      withBorder
      padding={0}
      flex={1}
      className={aligned ? classes.alignedCard : classes.card}
      // 切れ目のない英字の番組名、局名、タグも、カードの幅で折り返す (#2967)。
      style={{ overflowWrap: 'anywhere' }}
      renderRoot={(props) => (
        <Link
          {...props}
          to="/recordings/$recordingId"
          params={{ recordingId: recording.id }}
          state={
            listSearch === undefined
              ? undefined
              : { recordingsSearch: listSearch, recordingsIndex: index }
          }
          data-recording-id={recording.id}
          onClick={(event) => {
            props.onClick?.(event);
            // 同じタブで開くときだけ保存する。修飾キーや中クリックで新しいタブに開いたときは、この一覧から移らないので保存しない。
            if (
              !event.defaultPrevented &&
              event.button === 0 &&
              !event.metaKey &&
              !event.ctrlKey &&
              !event.shiftKey &&
              !event.altKey
            ) {
              onOpen?.();
            }
          }}
        />
      )}
    >
      <Box>
        {/* 視聴済みのマークをサムネイルに重ねるので、位置の基準になる枠で囲む。 */}
        <Box pos="relative">
          <RecordingPreviewThumbnail
            thumbnailUrl={recording.thumbnailUrl}
            previewUrl={recording.previewUrl}
            watchFrame={recording.watchFrame}
            progress={progress}
            recording={recording.state === 'RECORDING'}
          />
          {/* 視聴済みの録画は、サムネイルの右下にマークを出す (#2183)。右上と左上には、一覧が操作のボタンを重ねる。 */}
          {recording.watched === true && (
            <Badge
              pos="absolute"
              bottom={8}
              right={6}
              size="sm"
              color="dark"
              variant="filled"
              leftSection={<Check size={12} aria-hidden />}
            >
              {t('recordings.watched')}
            </Badge>
          )}
        </Box>
        {/* 番組名は 2 行までにし、1 行でも 2 行分の高さを取って、並んだカードの日時やサービスの行を揃える。 */}
        <Text size="sm" lineClamp={2} mih="2lh" mx="xs" mt="xs">
          <ProgramTitle name={recording.name} highlights={highlights} />
        </Text>
        <Text size="xs" c="dimmed" pt={4} mx="xs">
          {t('range', {
            from: (sameYear ? dateTimeFormat : yearDateTimeFormat).format(startAt),
            to: timeFormat.format(Date.parse(recording.endAt)),
          })}
        </Text>
      </Box>
      {/* マークの有無でカードの高さが変わらないよう、局名の行の右端に並べる。局名の幅が残らないほどマークが多いときだけ、次の行に折り返す。 */}
      <Group
        gap={6}
        mt="xs"
        mx="xs"
        justify="space-between"
        // 隣のカードのマークが次の行に折り返しても、局名を上に寄せてそろえる。
        style={{ alignContent: 'start' }}
      >
        <Text size="xs" c="dimmed" flex="1 1 0" miw="9em" data-recording-service>
          <ServiceLabel name={recording.service.name} logoUrl={recording.service.logoUrl} />
        </Text>
        <Group gap={6} maw="100%">
          {/* 受信に傷があれば、警告のマークを出す。数は、ツールチップと読み上げで示す。 */}
          {damaged && (
            <Tooltip label={t('recordings.qualityCounts', quality)}>
              <TriangleAlert
                size={14}
                color="var(--mantine-color-amber-filled)"
                role="img"
                aria-label={t('recordings.damagedWith', quality)}
              />
            </Tooltip>
          )}
          {/* 完了は当たり前なので出さず、失敗のように目を留めたい状態だけを出す。録画中はサムネイルに出す。 */}
          {/* ドロップありは、警告のマークで分かるので出さない。 */}
          {recording.state !== 'COMPLETED' &&
            recording.state !== 'RECORDING' &&
            !(recording.state === 'COMPLETED_WITH_ERRORS' && damaged) && (
              <RecordingStateBadge state={recording.state} size="xs" />
            )}
          {recording.scrambleWarning === true && <ScrambleBadge size="xs" />}
          {recording.replacedProgramName != null && (
            <Tooltip
              label={t('recordings.replacedProgram', { name: recording.replacedProgramName })}
              multiline
              maw={320}
            >
              <Badge size="xs" variant="light" color="amber">
                {t('recordings.replaced')}
              </Badge>
            </Tooltip>
          )}
          {/* CM の見分けで、いつもの見分け方で決められなかったか、映像の欠けが長ければ、マークを出す (#1508)。 */}
          {recording.cmDetectionNote != null && recording.cmDetectionNote !== '' && (
            <Tooltip
              label={t('recordings.cm.note', { note: recording.cmDetectionNote })}
              multiline
              maw={320}
            >
              <Scissors
                size={14}
                color="var(--mantine-color-amber-filled)"
                role="img"
                aria-label={t('recordings.cm.listNote')}
              />
            </Tooltip>
          )}
          {(recording.cmVideoMissingSeconds ?? 0) >= listedVideoMissingSeconds && (
            <Tooltip
              label={t('recordings.cm.videoMissing', {
                count: Math.round(recording.cmVideoMissingSeconds ?? 0),
              })}
            >
              <VideoOff
                size={14}
                color="var(--mantine-color-amber-filled)"
                role="img"
                aria-label={t('recordings.cm.listVideoMissing')}
              />
            </Tooltip>
          )}
        </Group>
      </Group>
      {/* タグは、ハッシュタグの形で並べる。 */}
      <Box px="xs" pb="xs">
        {tags.length > 0 && (
          <Group gap="xs" mt="xs">
            {tags.map((tag) => (
              <Text key={tag.id} span size="xs" c="dimmed">
                #{tag.name}
              </Text>
            ))}
          </Group>
        )}
      </Box>
    </Card>
  );
}
