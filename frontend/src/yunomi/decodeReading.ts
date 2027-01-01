// ブラウザの中でデコードする経路 (#1516) の様子を、再生の情報 (StreamInfo) が変換の経路から受け取るのと同じ形にする。
// 読んだ量、TS の異常の数、放送の映像、画面の時刻の起点を、変換の経路と同じく StreamMeter に渡し、映像だけの遅れも同じ形で出す。

import type { BroadcastRatesSnapshot } from './broadcastRates';
import { DecodeMedia } from './decodeMedia';
import type { DecodeStats } from './decodeProtocol';
import type { PlayerMedia } from './playerMedia';
import type { TsPlayerReading } from './streamMeter';
import type { VideoLag } from './useVideoLag';
import type { VideoLagStatus } from './videoLag';

// DecodeReadingInput は、DecodeMedia と worker から集めた、1 つの読み込みの様子。
export type DecodeReadingInput = {
  load: number;
  stats: DecodeStats;
  // receivedEnd は、届いた音の終わり (画面の時刻、秒)。分からなければ null。
  receivedEnd: number | null;
  // mediaOrigin は、画面の時刻 0 に当たる放送の PTS。分からなければ null。
  mediaOrigin: number | null;
  // rates は、この読み込みで最後に届いた、放送の内訳と TS の異常の数。まだ届いていなければ null。
  rates: BroadcastRatesSnapshot | null;
};

// decodeReading は、デコードの経路の様子を、変換の経路の読み込みの様子にする。
// 読んだ量のビットレートは、届いた音の終わりの進みあたりで数える (変換の経路の、変換を終えたメディアの終わりに当たる)。
// フレームレートは、worker が、新しく映したフィールドとフレームの数を、数えた時点の時刻と組にして計測したもの (shownFps) を出す。
// 画面の側で、1 秒ごとに届く数と再生位置を組にすると、届く時点と読む時点がずれて、値が揺れる。
export function decodeReading({
  load,
  stats,
  receivedEnd,
  mediaOrigin,
  rates,
}: DecodeReadingInput): TsPlayerReading {
  const { picture } = stats;

  return {
    load,
    bytesRead: stats.bytesRead,
    mediaEnd: receivedEnd ?? 0,
    // 届いた音の終わりが分かるまでは、区切りを作らない。0 から数えると、起点より前に読んだ分までその間の量になる。
    seeking: receivedEnd === null,
    transport:
      rates === null
        ? null
        : { dropped: rates.drops, errors: rates.errors, scrambled: rates.scrambled },
    source:
      picture === null
        ? null
        : {
            width: picture.width,
            height: picture.height,
            interlaced: picture.interlaced,
            film: picture.film,
            shownFps: stats.shownFps,
            // デコードの経路は、WebGL2 がなければ使えず、フィールドごとの表示もやめないので、どちらもない。
            unfiltered: false,
            fieldRateDropped: false,
            interpolated: picture.interpolated,
            upscaled: picture.upscaled,
            upscaledWithAnime4K: picture.anime4K,
            notUpscaled: picture.notUpscaled,
            hdr: picture.hdr,
          },
    decoder: stats.decoder,
    mediaOrigin,
    waited: stats.waited,
    finished: stats.finished,
  };
}

// decodeLagStatus は、worker が数えた映像だけの遅れを、再生の情報に出す形にする。
// デコードの経路は、映す時刻を worker の時計で決めるので、どの端末でも遅れを測れる。
export function decodeLagStatus(stats: DecodeStats | null): VideoLagStatus | null {
  if (stats === null) {
    return null;
  }

  return {
    measurable: true,
    lag: stats.lag.lag,
    maxLag: stats.lag.maxLag,
    jumps: stats.lag.jumps,
    dropRatio: null,
  };
}

// decodeVideoLag は、デコードの経路の映像だけの遅れを読むものを、再生の情報 (StreamInfo の videoLag) に渡す形で返す。
// media がデコードの経路でなければ、何も出さない。
export function decodeVideoLag(media: PlayerMedia | null): Pick<VideoLag, 'status'> {
  return {
    status: () => (media instanceof DecodeMedia ? decodeLagStatus(media.decodeStats) : null),
  };
}
