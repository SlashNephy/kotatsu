import { Alert } from '@mantine/core';
import { createFileRoute, Link, useNavigate } from '@tanstack/react-router';
import { useEffect, useEffectEvent, useState } from 'react';
import { useTranslation } from 'react-i18next';

import { PageLoader, ProgramTitle, PageBreadcrumbs } from '../../../futon';
import { readableParams } from '../../../futon/readableId';
import { TimeZoneContext } from '../../../futon/timeZone';
import { openOfflineRecording, type OfflineFiles } from '../../../offline/store';
import { streamFrom } from '../../../offline/streamFrom';
import type { PlayerMedia } from '../../../yunomi/playerMedia';
import { broadcastTime, recordingPosition } from '../../../yunomi/position';
import { VodPlayer } from '../../../yunomi/VodPlayer';
import { PlayerFallback } from '../../../yunomi/PlayerFallback';
import { useHostedWatch, useWatchMini } from '../../../yunomi/WatchHost';
import { WatchPage } from '../../../yunomi/WatchLayout';

export const Route = createFileRoute('/play/offline/$recordingId')({
  // URL には素の ID を出し、画面には GraphQL の ID を渡す (#1346)。
  params: readableParams('recordingId', 'Recording'),
  staticData: { fluid: true },
  component: OfflinePlayPage,
});

// OfflinePlayPage は、端末に保存した録画を再生する画面 (#480、設計書 7.8)。サーバーにつながらなくても見られるよう、
// GraphQL を読まず、保存した TS をブラウザの中で変換して流す (設計書 7.2)。プレイヤーは、録画と同じ VodPlayer を使う (#2244)。
// 画面は、アプリのルート要素に描く (#1602)。
function OfflinePlayPage() {
  const { recordingId } = Route.useParams();

  return useHostedWatch(<OfflinePlayWatch recordingId={recordingId} />);
}

// OfflinePlayWatch は、端末に保存した録画 recordingId を再生する画面の内容。
function OfflinePlayWatch({ recordingId }: { recordingId: string }) {
  const { t } = useTranslation();
  // 小さなプレイヤー (#1602) では、戻るリンクを出さず、映像だけにする。
  const mini = useWatchMini();
  // files は、開いた録画のファイル。読み込む前は undefined、保存していなければ null。
  const [files, setFiles] = useState<OfflineFiles | null | undefined>(undefined);
  // 別の録画に移ったときに、前の録画のファイルを新しい録画のプレイヤーに渡さないよう、描く間に先に消す (#2626)。
  const [filesFor, setFilesFor] = useState(recordingId);
  if (filesFor !== recordingId) {
    setFilesFor(recordingId);
    setFiles(undefined);
  }
  useEffect(() => {
    let active = true;
    openOfflineRecording(recordingId).then(
      (opened) => {
        if (active) {
          setFiles(opened);
        }
      },
      () => {
        if (active) {
          setFiles(null);
        }
      },
    );

    return () => {
      active = false;
    };
  }, [recordingId]);

  return (
    <WatchPage
      header={
        mini ? undefined : (
          <PageBreadcrumbs
            items={[
              { label: t('nav.offline'), renderRoot: (props) => <Link {...props} to="/offline" /> },
              { label: t('breadcrumbs.play') },
            ]}
          />
        )
      }
    >
      {files === undefined ? (
        <PageLoader />
      ) : files === null ? (
        <PlayerFallback>
          <Alert color="amber">{t('offline.notFound')}</Alert>
        </PlayerFallback>
      ) : (
        <OfflinePlayer key={recordingId} files={files} />
      )}
    </WatchPage>
  );
}

// useObjectURL は、file を読む blob: の URL を作り、使い終えたら手放す。
// 変換のプレイヤーは、この URL を Range で読むので、映像の途中へのシークもプレイヤーが受け持つ。
function useObjectURL(file: Blob | null): string | null {
  // URL は、作った元の file と組にして持ち、今の file のものだけを返す。file を替えたら、前の URL は返さない (#2626)。
  const [created, setCreated] = useState<{ file: Blob; url: string } | null>(null);
  useEffect(() => {
    if (file === null) {
      return;
    }
    const url = URL.createObjectURL(file);
    // oxlint-disable-next-line react/set-state-in-effect -- 作った blob: の URL は、手放すまで effect が持つので、作ったときに state へ渡すため (#2626)
    setCreated({ file, url });

    return () => URL.revokeObjectURL(url);
  }, [file]);

  return created !== null && created.file === file ? created.url : null;
}

// OfflinePlayer は、保存した録画 files を、端末に保存した録画の再生元として VodPlayer に渡す。
function OfflinePlayer({ files }: { files: OfflineFiles }) {
  const navigate = useNavigate();
  const { meta } = files;
  const videoURL = useObjectURL(files.video);
  const jikkyoURL = useObjectURL(files.jikkyo);
  // 保存した TS は、配信が切り詰めた 1 本のファイルなので、映像の時刻が、そのまま録画の始まりからの位置になる。
  // 長さは、プレイヤーがファイルから求めて映像の要素に渡す。分かるまでは、録画の時間帯から求める。
  const [duration, setDuration] = useState(() =>
    recordingPosition(meta.recordedFrom, meta.gaps, Date.parse(meta.recordedUntil)),
  );
  const [opening] = useState({ at: 0, skipped: false, resumed: false });
  if (videoURL === null) {
    return <PageLoader />;
  }

  // オフラインではサーバーのタイムゾーンを読めないので、保存したときのタイムゾーンで日時を書く。
  // 今のタイムゾーンは書き換えず、プレイヤーの中にだけ渡す。小さなプレイヤーで再生を続けたまま移ったオンラインの画面は、
  // サーバーのタイムゾーンで書く (#2331)。
  return (
    <TimeZoneContext value={meta.timeZone}>
      <VodPlayer
        source={{
          kind: 'RECORDING',
          target: meta.id,
          program: { id: meta.id, name: meta.name },
          title: <ProgramTitle name={meta.name} />,
          serviceName: meta.serviceName,
          serviceLogoUrl: null,
          time: meta,
          description: null,
          artwork: null,
          previewUrl: null,
          // サーバーの変換は使えないので、ブラウザの中で変換する経路だけにする (設計書 7.2)。
          transcoding: { available: false, presets: [] },
          videoFormat: 'HD',
          inheritCap: false,
          streamUrl: videoURL,
          hlsUrl: null,
          audios: null,
          duration,
          seekLimit: duration,
          opening,
          initialSeek: null,
          initial: 0,
          growing: false,
          clockAt: (seconds) => broadcastTime(meta.recordedFrom, meta.gaps, seconds),
          bands: [],
          cmSections: null,
          jikkyo:
            files.jikkyo === null
              ? null
              : {
                  url: jikkyoURL,
                  live: null,
                  others: null,
                  nicolog: null,
                  growing: false,
                  recordedFrom: meta.recordedFrom,
                  gaps: meta.gaps,
                },
          autoCaptions: [],
          remote: false,
          topBitrate: null,
          streamInfo: {},
          recordingId: null,
          stop: () => void navigate({ to: '/offline' }),
          local: true,
          // この端末でデコードする経路では、シークしたときと再開するときに、保存したファイルを切り出して読み直す (#2166)。
          streamFrom: async (seconds) => {
            // 切り出す位置を読めなければ、先頭から読む。ファイルを読めなければ、プレイヤーがエラーを出す。
            const { blob, at } = await streamFrom(
              { video: files.video, recordedFrom: meta.recordedFrom, gaps: meta.gaps },
              seconds,
            ).catch(() => ({ blob: files.video, at: 0 }));
            const url = URL.createObjectURL(blob);

            return { url, at, release: () => URL.revokeObjectURL(url) };
          },
        }}
      >
        {({ media }) => <OfflineDuration media={media} onDuration={setDuration} />}
      </VodPlayer>
    </TimeZoneContext>
  );
}

// OfflineDuration は、プレイヤーがファイルから求めた長さを、onDuration で画面に渡す。描くものはない。
function OfflineDuration({
  media,
  onDuration,
}: {
  media: PlayerMedia | null;
  onDuration: (seconds: number) => void;
}) {
  // 渡された onDuration が変わっても、聞き直さずに最新のものを呼ぶ (#2626)。
  const report = useEffectEvent(onDuration);
  useEffect(() => {
    if (media === null) {
      return;
    }
    const update = () => {
      if (Number.isFinite(media.duration) && media.duration > 0) {
        report(media.duration);
      }
    };
    media.addEventListener('durationchange', update);
    update();

    return () => media.removeEventListener('durationchange', update);
  }, [media]);

  return null;
}
