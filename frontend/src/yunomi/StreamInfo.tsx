import type { BroadcastRatesSnapshot } from './broadcastRates';
import { Button, Group, ScrollArea, Stack, Text } from '@mantine/core';
import {
  useEffect,
  useEffectEvent,
  useRef,
  useState,
  type PointerEvent,
  type RefObject,
} from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useSubscription } from 'react-relay';
import type { TFunction } from 'i18next';

import type { KindBitrates } from '../recordings/streamQuality';
import type {
  StreamInfoLiveRatesSubscription,
  StreamInfoLiveRatesSubscription$data,
} from './__generated__/StreamInfoLiveRatesSubscription.graphql';

import { readVideoStats, type VideoStats } from './videoStats';
import { useTimeshiftRates } from './useTimeshiftRates';
import { languageName, useQualityName } from './QualitySelect';
import {
  StreamMeter,
  audioFormatKey,
  codecName,
  continuesFrames,
  formatBitrate,
  frameRate,
  historySeconds,
  shownFrameRate,
  type EncodedStream,
  type FrameCount,
  type HlsSegment,
  type SourcePicture,
  type TransportCounts,
  type TsPlayerReading,
} from './streamMeter';
import {
  broadcastDelaySeconds,
  browserClockSample,
  type BroadcastClockSample,
} from './broadcastDelay';
import type { LiveCatchUp } from './liveCatchUp';
import type { LiveBufferStatus } from './liveBuffer';
import type { VideoLag } from './useVideoLag';
import type { VideoLagStatus } from './videoLag';
import { audioStep, type NetworkStatus } from './networkQuality';
import { original, type KyusuAudio, remuxed } from './route';
import type { NetworkQuality } from './useNetworkQuality';
import classes from './StreamInfo.module.css';
import type { DecoderInUse } from './decodeProtocol';
import type { PlayerMedia } from './playerMedia';

// useStreamMeter は、再生している経路から届く様子を蓄積する StreamMeter を作る (#828)。
// routeKey (画質の名前) が変わったら、前の経路の様子を破棄する。
export function useStreamMeter(routeKey: string | null) {
  const [meter] = useState(() => new StreamMeter());
  useEffect(() => {
    meter.reset();
  }, [meter, routeKey]);

  return {
    meter,
    onReading: (reading: TsPlayerReading) => meter.feedTs(Date.now(), reading),
    onSegment: (segment: HlsSegment) => meter.feedSegment(Date.now(), segment),
    onBroadcastRates: (rates: BroadcastRatesSnapshot) => meter.feedBroadcast(Date.now(), rates),
  };
}

// StreamAudio は、EPG から読んだ番組の音声 (GraphQL の ProgramAudio)。
export type StreamAudio = {
  readonly componentType: number;
  readonly languages: ReadonlyArray<string>;
  readonly samplingRate: number;
};

// Snapshot は、1 秒ごとに読む、右のカラムに出す様子。
type Snapshot = {
  rate: number | null;
  history: (number | null)[];
  transport: TransportCounts | null;
  source: SourcePicture | null;
  decoder: DecoderInUse | null;
  encoded: EncodedStream | null;
  video: VideoStats | null;
  fps: number | null;
  // delay は、映しているフレームが放送から遅れている秒数 (#1515)。出せなければ null。
  delay: number | null;
  // browserKinds は、ブラウザが受け取った TS から数えた放送の内訳 (#2665)。数えていなければ null。
  browserKinds: KindBitrates | null;
  // liveBuffer は、ライブの低遅延モードの制御の様子 (#1514)。制御していなければ null。
  liveBuffer: LiveBufferStatus | null;
  // videoLag は、映像だけの遅れと飛び直しの様子 (#1513)。計測していなければ null。
  videoLag: VideoLagStatus | null;
  // network は、回線の側の判定の様子 (#1513)。判定していなければ null。
  network: NetworkStatus | null;
};

// maxDelaySeconds は、放送からの遅れとして出す上限。これを超える値は、組と画面の時刻の取り違えとみなして出さない。
const maxDelaySeconds = 3_600;

// snapshotIntervalMs は、様子を読み直す間隔。
const snapshotIntervalMs = 1_000;
// fpsWindow は、フレームレートを平均する、読み直しの回数。
const fpsWindow = 5;

// pictureLabel は、映像の大きさを、1440×1080i のように書く。走査の方式が分からなければ、大きさだけにする。
function pictureLabel(width: number, height: number, interlaced: boolean | null): string {
  const scan = interlaced === null ? '' : interlaced ? 'i' : 'p';

  return `${width}×${height}${scan}`;
}

// audioLabel は、番組の音声の 1 つを、「ステレオ 48 kHz 日本語」のように書く。
function audioLabel(t: TFunction, audio: StreamAudio): string {
  const key = audioFormatKey(audio.componentType);
  const parts = [
    key === null
      ? t('player.streamInfo.audioFormat.other', { type: audio.componentType })
      : t(`player.streamInfo.audioFormat.${key}`),
    t('player.streamInfo.samplingRate', { khz: audio.samplingRate / 1_000 }),
    ...audio.languages.map((code) => languageName(t, code)),
  ];

  return parts.join(' ');
}

type Props = {
  meter: StreamMeter;
  media: PlayerMedia | null;
  // quality は、今の経路を表す画質の名前。
  quality: string | null;
  // kind は、再生している経路。ブラウザ内での変換 (convert) か、ブラウザの中でのデコード (decode) か、kyusu の HLS (kyusu) か。
  // decode は、変換の経路と同じく、届いた TS から数えた様子を出す。
  kind: 'convert' | 'decode' | 'remux' | 'kyusu' | null;
  // audios は、EPG から読んだ番組の音声。分からなければ null。
  audios: ReadonlyArray<StreamAudio> | null;
  // average は、ブラウザ内での変換とデコードで、届いた TS から計測せずに出す平均のビットレート (bps)。録画とタイムシフトのバッファの
  // 再生では、プレイヤーが変換よりずっと先まで読むので、読んだバイト数からは測れない。分からなければ null。
  // 渡さなければ (ライブ)、届いた TS から計測する。
  average?: number | null;
  // transport は、プレイヤーが数えた数の代わりに出す、TS のパケットの異常の数。録画では、録画しながらサーバーが数えた数を渡す。
  // プレイヤーは、録画ファイルを読み始めたところでも、ドロップとして数えることがある。
  transport?: TransportCounts | null;
  // serviceId は、ライブ視聴のサービスの ID。渡せば、放送の内訳を tenban から購読する (#812、#1156)。
  serviceId?: string;
  // kyusuPreset と kyusuAudio は、kyusu の経路でライブの端を見ている間の、画質と音声。渡せば、見ているセッションの kyusu が数えた内訳を購読する (#2665)。
  // kyusuPreset が null か、渡さなければ、購読しない。
  kyusuPreset?: string | null;
  kyusuAudio?: KyusuAudio;
  // bufferAt は、kyusu の経路でタイムシフトのバッファを再生している間に渡す、再生している位置の放送時刻 (Unix ミリ秒) を返す関数 (#2665)。
  // 渡せば、その位置の内訳を、tenban がバッファのファイルから数えたものにする。
  bufferAt?: () => number | null;
  // browserRates は、ブラウザが TS を受け取る経路 (ブラウザの中で変換する経路と decode の経路) で渡す (#2665)。渡せば、放送の内訳と時計を、
  // ブラウザが受け取った TS から数えたもの (meter.broadcast) にし、tenban から購読しない。clock が偽なら (タイムシフトのバッファの再生)、
  // 放送の時計は使わない。serverOffset は、tenban の時計から端末の時計を引いた量 (ミリ秒)。
  browserRates?: { clock: boolean; serverOffset: RefObject<number | null> };
  // recordedKinds は、録画の、PID の種類ごとの平均のビットレート (#1156)。分からなければ null。
  recordedKinds?: KindBitrates | null;
  // liveCatchUp は、ライブの低遅延モードの制御 (#1514)。渡せば、目標量と保存した下限などを出し、下限を破棄するボタンを出す。
  liveCatchUp?: LiveCatchUp;
  // videoLag は、映像だけの遅れの制御 (#1513)。渡せば、計測した遅れと飛び直した回数を出す。
  videoLag?: Pick<VideoLag, 'status'>;
  // network は、回線の側の判定 (#1513)。渡せば、受け取りの速さと足りない兆候、プローブのデータの速さを出す。
  network?: Pick<NetworkQuality, 'status'>;
  // height は、枠の高さ。CSS の長さで渡す。
  height?: string | number;
};

// StreamInfo は、右のカラムの「情報」(#828)。届いた映像のビットレートの推移と、放送の形式、再生の様子を出す。
// ブラウザ内での変換では、届いた TS 全体のビットレートと、TS のパケットの異常の数を出す。kyusu の経路では、
// エンコードした後のセグメントのビットレートと、hls.js が推定した帯域を出す。
export function StreamInfo({
  meter,
  media,
  quality,
  kind,
  audios,
  average,
  transport: recordedTransport,
  serviceId,
  kyusuPreset = null,
  kyusuAudio = 1,
  bufferAt,
  browserRates,
  recordedKinds,
  liveCatchUp,
  videoLag,
  network,
  height = 240,
}: Props) {
  const { t } = useTranslation();
  const qualityName = useQualityName();
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null);
  // clock は、tenban から届いた最新の放送の時計 (#1515)。届いた端末の時刻も添える。
  const clock = useRef<BroadcastClockSample | null>(null);
  // readLiveBuffer は、低遅延モードの制御の様子を読む。画面を描き直すたびに読み直しの間隔を作り直さないよう、effect の外から読む。
  const readLiveBuffer = useEffectEvent(() => liveCatchUp?.status() ?? null);
  const readVideoLag = useEffectEvent(() => videoLag?.status() ?? null);
  const readNetwork = useEffectEvent(() => network?.status() ?? null);
  const readBrowserRates = useEffectEvent(() => browserRates);
  // subscribed は、kyusu が数えた内訳を購読しているかどうか。kyusu の経路でライブの端を見ている間だけ購読する (#2665)。
  const subscribed =
    serviceId !== undefined &&
    browserRates === undefined &&
    bufferAt === undefined &&
    kyusuPreset !== null;
  const readSubscribed = useEffectEvent(() => subscribed);
  useEffect(() => {
    const frames: FrameCount[] = [];
    // browserKinds は、最後に出せたブラウザの内訳。区間を計測できなかった回 (シークの直後など) は、前の値を出し続ける。
    let browserKinds: KindBitrates | null = null;
    const update = () => {
      const now = Date.now();
      const browser = readBrowserRates();
      if (browser === undefined) {
        browserKinds = null;
        // 購読をやめたら (バッファへ移ったときなど)、前に届いた放送の時計は使わない。
        if (!readSubscribed()) {
          clock.current = null;
        }
      } else {
        const counted = meter.broadcast;
        const bps = counted?.rates.bps ?? null;
        if (counted === null) {
          browserKinds = null;
        } else if (bps !== null) {
          browserKinds = bps;
        }
        clock.current =
          browser.clock && counted !== null && counted.rates.clock !== null
            ? // 「放送から」は同じ時計どうしの差なので、ずれを計測する前は 0 としてよい。
              browserClockSample(counted.rates.clock, counted.at, browser.serverOffset.current ?? 0)
            : null;
      }
      const quality = media?.getVideoPlaybackQuality?.();
      if (media !== null && quality !== undefined && !media.paused) {
        const next = { frames: quality.totalVideoFrames, time: media.currentTime };
        const previous = frames.at(-1);
        // シークや読み直しを挟んだら、その前の点を破棄する。
        if (
          previous !== undefined &&
          !continuesFrames(previous, next, snapshotIntervalMs / 1_000, media.playbackRate)
        ) {
          frames.length = 0;
        }
        frames.push(next);
        if (frames.length > fpsWindow) {
          frames.shift();
        }
      }
      const first = frames[0];
      const last = frames.at(-1);
      setSnapshot({
        rate: meter.bitrate.rate(now),
        history: meter.bitrate.history(now),
        transport: meter.transport,
        source: meter.source,
        decoder: meter.decoder,
        encoded: meter.encoded,
        video: media === null ? null : readVideoStats(media),
        fps: first === undefined || last === undefined ? null : frameRate(first, last),
        delay: delayOf(media, meter.mediaOrigin, clock.current, now),
        browserKinds,
        liveBuffer: readLiveBuffer(),
        videoLag: readVideoLag(),
        network: readNetwork(),
      });
    };
    update();
    const timer = setInterval(update, snapshotIntervalMs);

    return () => clearInterval(timer);
  }, [meter, media]);

  // live は、tenban から届いた放送の内訳。購読していないか、まだ届いていなければ null。
  const [live, setLive] = useState<LiveRates | null>(null);
  // 購読をやめたら (ブラウザが数える経路やバッファの再生に替えたら)、購読をやめる前に届いた内訳は使わない。
  const counted = subscribed ? live : null;
  // bufferKinds は、kyusu の経路でバッファを再生している間に、tenban がバッファから数えた内訳 (#2665)。
  const bufferKinds = useTimeshiftRates(
    bufferAt === undefined ? null : (serviceId ?? null),
    bufferAt ?? (() => null),
  );
  const liveKinds: KindBitrates | null =
    counted !== null
      ? {
          video: counted.videoBps,
          audio: counted.audioBps,
          other: counted.otherBps,
          psi: counted.psiBps,
          unknown: counted.unknownBps,
        }
      : (bufferKinds ?? snapshot?.browserKinds ?? null);
  const kinds: KindBitrates | null = liveKinds ?? recordedKinds ?? null;
  const stats = snapshot?.video ?? null;
  const liveBuffer = snapshot?.liveBuffer ?? null;
  const lag = snapshot?.videoLag ?? null;
  const net = snapshot?.network ?? null;
  const encoded = snapshot?.encoded ?? null;
  const source = snapshot?.source ?? null;
  const decoder = snapshot?.decoder ?? null;
  // TS の異常の数は、録画では録画しながら数えた数を、ブラウザ内での変換ではプレイヤーが数えた数を、
  // kyusu の経路のライブの端では、放送の内訳と一緒に届いた、kyusu が数えた数を出す。kyusu の経路でバッファを再生している間は、
  // 数え始めてからの合計がないので出さない (#2665)。
  const transport =
    recordedTransport !== undefined
      ? recordedTransport
      : kind === 'kyusu' && counted !== null
        ? {
            dropped: Number(counted.drops),
            errors: Number(counted.errors),
            scrambled: Number(counted.scrambled),
          }
        : (snapshot?.transport ?? null);
  // browserTs は、ブラウザが TS を受け取って、読んだ量と異常の数を数える経路か。
  const browserTs = kind === 'convert' || kind === 'decode' || kind === 'remux';
  const transportShown = browserTs || recordedTransport !== undefined || counted !== null;
  // averaged は、計測した値でなく平均を出すかどうか。
  const averaged = browserTs && average !== undefined;
  const rate = averaged ? average : (snapshot?.rate ?? null);
  const fps = shownFrameRate(browserTs ? source : null, snapshot?.fps ?? null);
  // sourceLabel は、再生の情報の「放送の映像」に出す文。フレームを補間しているときは、そう添える (#1655)。
  const sourceLabel = (source: SourcePicture) => {
    const label = source.film
      ? t('player.streamInfo.film', {
          picture: pictureLabel(source.width, source.height, source.interlaced),
        })
      : // WebGL2 がなく解除できないときは、インターレースの映像に、そう添える (#1617)。
        source.unfiltered && source.interlaced !== false
        ? t('player.streamInfo.unfiltered', {
            picture: pictureLabel(source.width, source.height, source.interlaced),
          })
        : // 表示が追いつかず、フィールドごとの表示をやめたときは、そう添える (#1655)。
          source.fieldRateDropped && source.interlaced !== false
          ? t('player.streamInfo.fieldRateDropped', {
              picture: pictureLabel(source.width, source.height, source.interlaced),
            })
          : pictureLabel(source.width, source.height, source.interlaced);

    const interpolated = source.interpolated
      ? t('player.streamInfo.interpolated', { label })
      : label;
    // 擬似 HDR で描いているときは、そう添える (#1656)。
    const shown = source.hdr ? t('player.streamInfo.hdr', { label: interpolated }) : interpolated;

    // 拡大して描いているときは、描いている大きさを添える (#1654)。拡大を入れているのに、映す大きさが元の大きさ以下で
    // 拡大していないときは、映す大きさを添えて、拡大しない理由を示す。
    if (source.upscaled !== null) {
      return t(
        source.upscaledWithAnime4K
          ? 'player.streamInfo.upscaledWithAnime4K'
          : 'player.streamInfo.upscaled',
        {
          label: shown,
          width: source.upscaled.width,
          height: source.upscaled.height,
        },
      );
    }

    return source.notUpscaled === null
      ? shown
      : t('player.streamInfo.notUpscaled', {
          label: shown,
          width: source.notUpscaled.width,
          height: source.notUpscaled.height,
        });
  };
  // 再生している映像の大きさは、プレイリストに書いてあればそれを、なければ video から読む。
  const size =
    encoded !== null && encoded.width > 0
      ? pictureLabel(encoded.width, encoded.height, null)
      : stats !== null && stats.width > 0
        ? pictureLabel(stats.width, stats.height, null)
        : null;
  const codecs =
    encoded === null
      ? []
      : [encoded.videoCodec, encoded.audioCodec].flatMap((codec) =>
          codec === null ? [] : [codecName(codec)],
        );
  const playing = size === null ? '-' : [size, ...codecs].join(' ');

  return (
    <ScrollArea h={height} type="auto">
      <Stack gap="sm" p="sm">
        <div>
          <Text size="xs" c="dimmed">
            {kind === 'kyusu'
              ? t('player.streamInfo.bitrateSegment')
              : averaged
                ? t('player.streamInfo.bitrateAverage')
                : t('player.streamInfo.bitrateTs')}
          </Text>
          <Text size="xl" fw={700} className={classes.value}>
            {rate === null ? '-' : formatBitrate(rate)}
          </Text>
          {!averaged && <Sparkline values={snapshot?.history ?? []} />}
        </div>
        {subscribed && serviceId !== undefined && kyusuPreset !== null && (
          <LiveRatesSubscriber
            serviceId={serviceId}
            kyusuPreset={kyusuPreset}
            kyusuAudio={kyusuAudio}
            onRates={(rates) => {
              setLive(rates);
              clock.current =
                rates?.broadcastClock == null
                  ? null
                  : {
                      pcr: rates.broadcastClock.pcr,
                      receivedAt: Date.parse(rates.broadcastClock.receivedAt),
                      serverTime: Date.parse(rates.serverTime),
                      arrivedAt: Date.now(),
                    };
            }}
          />
        )}
        {kinds !== null && (
          <div>
            <Text size="xs" c="dimmed">
              {liveKinds !== null
                ? t('player.streamInfo.breakdownLive')
                : t('player.streamInfo.breakdownRecorded')}
            </Text>
            <dl className={classes.list}>
              {(
                [
                  ['VIDEO', kinds.video],
                  ['AUDIO', kinds.audio],
                  ['OTHER', kinds.other],
                  ['PSI', kinds.psi],
                  ['UNKNOWN', kinds.unknown],
                ] as const
              ).map(([key, bps]) => (
                <BreakdownRow
                  key={key}
                  label={t(`recordings.streamQuality.kind.${key}`)}
                  bps={bps}
                />
              ))}
            </dl>
          </div>
        )}
        <dl className={classes.list}>
          <dt>{t('player.stats.quality')}</dt>
          <dd>{quality === null ? '-' : qualityName(quality)}</dd>
          {browserTs && (
            <>
              <dt>{t('player.streamInfo.source')}</dt>
              <dd>{source === null ? '-' : sourceLabel(source)}</dd>
            </>
          )}
          {kind === 'decode' && (
            <>
              <dt>{t('player.streamInfo.decoder')}</dt>
              <dd>
                {decoder === null
                  ? '-'
                  : t(`player.streamInfo.decoders.${decoder.name}`, { count: decoder.threads })}
              </dd>
            </>
          )}
          {/* 放送からの遅れは、ブラウザが TS を受け取る経路 (変換、デコード、詰め替え) で、tenban から放送の時計が届いたときだけ出す (#1515)。 */}
          {snapshot?.delay != null && (
            <>
              <dt>{t('player.streamInfo.broadcastDelay')}</dt>
              <dd>
                {t('player.streamInfo.broadcastDelaySeconds', {
                  seconds: snapshot.delay.toFixed(1),
                })}
              </dd>
            </>
          )}
          <dt>{t('player.streamInfo.playing')}</dt>
          <dd>{playing}</dd>
          <dt>{t('player.streamInfo.frameRate')}</dt>
          <dd>{fps === null ? '-' : `${fps.toFixed(2)} fps`}</dd>
          <dt>{t('player.streamInfo.audio')}</dt>
          <dd>
            {audios === null || audios.length === 0
              ? '-'
              : audios.map((audio, i) => <div key={i}>{audioLabel(t, audio)}</div>)}
          </dd>
          {kind === 'kyusu' && (
            <>
              <dt>{t('player.streamInfo.bandwidth')}</dt>
              <dd>{encoded?.bandwidth == null ? '-' : formatBitrate(encoded.bandwidth)}</dd>
            </>
          )}
          {transportShown && (
            <>
              <dt>{t('player.streamInfo.transport')}</dt>
              <dd>
                {transport === null
                  ? '-'
                  : t('player.streamInfo.transportCounts', {
                      dropped: transport.dropped,
                      errors: transport.errors,
                      scrambled: transport.scrambled,
                    })}
              </dd>
            </>
          )}
          <dt>{t('player.stats.droppedFrames')}</dt>
          <dd>
            {stats?.dropped == null || stats.total == null
              ? '-'
              : `${stats.dropped} / ${stats.total}`}
          </dd>
          <dt>{t('player.stats.buffered')}</dt>
          <dd>
            {stats === null
              ? '-'
              : t('player.stats.seconds', { seconds: stats.buffered.toFixed(1) })}
          </dd>
          <dt>{t('player.stats.rate')}</dt>
          <dd>{stats === null ? '-' : `${stats.rate}×`}</dd>
          {lag !== null && (
            <>
              <dt>{t('player.streamInfo.videoLag')}</dt>
              <dd>
                {lag.measurable
                  ? t('player.streamInfo.videoLagValue', {
                      lag: lag.lag === null ? '-' : lag.lag.toFixed(3),
                      max: lag.maxLag.toFixed(3),
                      jumps: lag.jumps,
                    })
                  : t('player.streamInfo.videoLagUnmeasurable', { jumps: lag.jumps })}
              </dd>
            </>
          )}
          {net !== null && (
            <>
              <dt>{t('player.streamInfo.network')}</dt>
              <dd>
                {t('player.streamInfo.networkValue', {
                  rate:
                    net.receiveRate === null
                      ? t('player.streamInfo.networkUnknownRate')
                      : formatBitrate(net.receiveRate),
                  signals:
                    net.signals.length === 0
                      ? t('player.streamInfo.networkNone')
                      : net.signals
                          .map((signal) => t(`player.streamInfo.networkSignals.${signal}`))
                          .join(t('player.streamInfo.networkSignalSeparator')),
                })}
                {net.probe !== null && (
                  <>
                    <br />
                    {t('player.streamInfo.networkProbe', {
                      rate: formatBitrate(net.probe.bps),
                      ago: Math.round(net.probe.ageMs / 1_000),
                    })}
                  </>
                )}
                {net.lastStep !== null && (
                  <>
                    <br />
                    {t('player.streamInfo.networkLastStep', {
                      name:
                        net.lastStep.to === original || net.lastStep.to === remuxed
                          ? t('player.originalShort')
                          : net.lastStep.to === audioStep
                            ? t('player.audioOnly')
                            : net.lastStep.to,
                      signals:
                        net.lastStep.signals.length === 0
                          ? t('player.streamInfo.networkNone')
                          : net.lastStep.signals
                              .map((signal) => t(`player.streamInfo.networkSignals.${signal}`))
                              .join(t('player.streamInfo.networkSignalSeparator')),
                      ago: Math.round(net.lastStep.ageMs / 1_000),
                    })}
                  </>
                )}
                {net.nextProbeIn !== null && (
                  <>
                    <br />
                    {t('player.streamInfo.networkNextProbe', {
                      seconds: Math.ceil(net.nextProbeIn / 1_000),
                    })}
                  </>
                )}
              </dd>
            </>
          )}
          {liveBuffer !== null && (
            <>
              <dt>{t('player.streamInfo.liveBufferTarget')}</dt>
              <dd>{t('player.stats.seconds', { seconds: liveBuffer.target.toFixed(1) })}</dd>
              <dt>{t('player.streamInfo.liveBufferFloor')}</dt>
              <dd>
                <Group gap="xs" wrap="nowrap">
                  {t('player.stats.seconds', { seconds: liveBuffer.floor.toFixed(1) })}
                  {/* 回線を繋ぎ替えた直後に、前の経路の値のまま遅れるのを解くため、保存した下限を破棄できるようにする。 */}
                  {liveBuffer.learned && (
                    <Button
                      size="compact-xs"
                      variant="light"
                      onClick={() => {
                        liveCatchUp?.forgetFloor();
                        setSnapshot((prev) =>
                          prev === null
                            ? prev
                            : { ...prev, liveBuffer: liveCatchUp?.status() ?? null },
                        );
                      }}
                    >
                      {t('player.streamInfo.liveBufferForget')}
                    </Button>
                  )}
                </Group>
              </dd>
              <dt>{t('player.streamInfo.liveBufferGap')}</dt>
              <dd>{t('player.stats.seconds', { seconds: liveBuffer.maxGap.toFixed(1) })}</dd>
              <dt>{t('player.streamInfo.liveBufferRateChanges')}</dt>
              <dd>
                {t('player.streamInfo.liveBufferCounts', {
                  changes: liveBuffer.rateChanges,
                  stalls: liveBuffer.stalls,
                })}
              </dd>
            </>
          )}
        </dl>
      </Stack>
    </ScrollArea>
  );
}

// sparklineWidth と sparklineHeight は、グラフの座標の大きさ。表示の幅は、枠に合わせて伸ばす。
const sparklineWidth = 240;
const sparklineHeight = 48;

// Sparkline は、直近の 1 秒ごとのビットレートの線。カーソルを乗せた位置の値を出す。値のない秒は、線を切る。
function Sparkline({ values }: { values: readonly (number | null)[] }) {
  const { t } = useTranslation();
  const [hover, setHover] = useState<number | null>(null);
  const svgRef = useRef<SVGSVGElement | null>(null);
  const known = values.filter((value): value is number => value !== null);
  // 上に少し余白を残し、線が上端に貼り付かないようにする。
  const max = known.length === 0 ? 1 : Math.max(...known) * 1.15;
  const x = (i: number) => (i / Math.max(historySeconds - 1, 1)) * sparklineWidth;
  const y = (value: number) => sparklineHeight - (value / max) * sparklineHeight;
  let path = '';
  let drawing = false;
  values.forEach((value, i) => {
    if (value === null) {
      drawing = false;

      return;
    }
    path += `${drawing ? 'L' : 'M'}${x(i).toFixed(1)},${y(value).toFixed(1)}`;
    drawing = true;
  });
  const onMove = (event: PointerEvent<SVGSVGElement>) => {
    const rect = svgRef.current?.getBoundingClientRect();
    if (rect === undefined || rect.width === 0) {
      return;
    }
    const ratio = Math.min(Math.max((event.clientX - rect.left) / rect.width, 0), 1);
    setHover(Math.round(ratio * (historySeconds - 1)));
  };
  const hovered = hover === null ? null : (values[hover] ?? null);

  return (
    <div className={classes.sparkline}>
      <svg
        ref={svgRef}
        viewBox={`0 0 ${sparklineWidth} ${sparklineHeight}`}
        preserveAspectRatio="none"
        role="img"
        aria-label={t('player.streamInfo.bitrateHistory', { seconds: historySeconds })}
        onPointerMove={onMove}
        onPointerLeave={() => setHover(null)}
      >
        <line
          className={classes.baseline}
          x1={0}
          x2={sparklineWidth}
          y1={sparklineHeight}
          y2={sparklineHeight}
        />
        <path className={classes.line} d={path} />
        {hover !== null && (
          <line
            className={classes.crosshair}
            x1={x(hover)}
            x2={x(hover)}
            y1={0}
            y2={sparklineHeight}
          />
        )}
      </svg>
      <Text size="xs" c="dimmed" className={classes.caption}>
        {hover === null
          ? t('player.streamInfo.bitrateHistory', { seconds: historySeconds })
          : `${
              hover === historySeconds - 1
                ? t('player.streamInfo.now')
                : t('player.streamInfo.secondsAgo', { seconds: historySeconds - 1 - hover })
            }: ${hovered === null ? '-' : formatBitrate(hovered)}`}
      </Text>
    </div>
  );
}

// BreakdownRow は、放送の内訳の 1 行。
function BreakdownRow({ label, bps }: { label: string; bps: number }) {
  return (
    <>
      <dt>{label}</dt>
      <dd>{formatBitrate(bps)}</dd>
    </>
  );
}

type LiveRates = StreamInfoLiveRatesSubscription$data['liveStreamRates'];

// LiveRatesSubscriber は、kyusu の経路のライブのサービスの内訳を tenban から購読し、届くたびに onRates に渡す (#812)。
// 画質 kyusuPreset と音声 kyusuAudio のセッションの kyusu が数えた内訳を、tenban が取得して送る (#2665)。
function LiveRatesSubscriber({
  serviceId,
  kyusuPreset,
  kyusuAudio,
  onRates,
}: {
  serviceId: string;
  kyusuPreset: string;
  kyusuAudio: KyusuAudio;
  onRates: (rates: LiveRates | null) => void;
}) {
  const config = {
    subscription: graphql`
      subscription StreamInfoLiveRatesSubscription(
        $service: ID!
        $session: LiveStreamSessionInput
      ) {
        liveStreamRates(service: $service, session: $session) {
          videoBps
          audioBps
          otherBps
          psiBps
          unknownBps
          totalBps
          drops
          errors
          scrambled
          broadcastClock {
            pcr
            receivedAt
          }
          serverTime
        }
      }
    `,
    variables: {
      service: serviceId,
      session: { preset: kyusuPreset, audio: kyusuAudio },
    },
    onNext: (response: StreamInfoLiveRatesSubscription['response'] | null | undefined) => {
      if (response) {
        onRates(response.liveStreamRates);
      }
    },
    // 数えられなければ (チューナーサーバーがないなど)、内訳を出さない。
    onError: () => onRates(null),
  };
  useSubscription<StreamInfoLiveRatesSubscription>(config);

  return null;
}

// delayOf は、映しているフレームが放送から遅れている秒数を返す (#1515)。映像、画面の時刻の起点、放送の時計のどれかがなければ null。
function delayOf(
  media: PlayerMedia | null,
  mediaOrigin: number | null,
  clock: BroadcastClockSample | null,
  now: number,
): number | null {
  if (media === null || mediaOrigin === null || clock === null) {
    return null;
  }
  const delay = broadcastDelaySeconds(media.currentTime, mediaOrigin, clock, now);

  return Math.abs(delay) > maxDelaySeconds ? null : delay;
}
