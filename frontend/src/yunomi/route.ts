// 再生の経路を選ぶ (設計書 7.1)。端末の能力と、サーバー側でのトランスコード (kyusu) の有無と、放送の映像の種類から決める。
import { demoStreamURL, demoUhdStreamURL } from '../demo/streamURL';

// Capabilities は、端末で使える再生の仕組み。
export type Capabilities = {
  // convert は、ブラウザの中で MPEG-2 を H.264 に変換して再生できるかどうか。
  // MediaSource か ManagedMediaSource (iPhone、#1256) で H.264 を再生できる必要がある。
  convert: boolean;
  // hls は、kyusu の HLS を hls.js で再生できるかどうか。
  hls: boolean;
  // hevc は、HEVC の映像を再生できるかどうか。できなければ、HEVC の画質を選ばせない。
  hevc: boolean;
  // hevcUhd は、BS4K の映像 (HEVC Main10、2160p) をそのまま再生できるかどうか (#806)。
  // できなければ、ブラウザの中で詰め替える経路と、kyusu の映像を変換しない画質を選ばせない。
  hevcUhd: boolean;
  // decode は、ブラウザの中で MPEG-2 をデコードして再生できるかどうか (#1516)。WASM の SIMD、worker の OffscreenCanvas、
  // GPU で描く WebGL2、AudioContext が要る。
  decode: boolean;
};

// passthrough は、映像を変換しない (BS4K の HEVC をそのまま送る) 画質かどうか。
// videoBitrate は、映像の平均のビットレート (kbps、設計書 7.3)。分からなければ省く。
export type Preset = { name: string; codec: string; passthrough: boolean; videoBitrate?: number };

export type Transcoding = { available: boolean; presets: readonly Preset[] };

// VideoFormat は、放送の映像の種類 (#806)。HD は 2K 以下、UHD は BS4K、SHV は BS8K。
export type VideoFormat = 'HD' | 'UHD' | 'SHV';

// toVideoFormat は、GraphQL の映像の種類を VideoFormat にする。知らない値 (サーバーが新しい) なら、
// ブラウザの中での変換を選ばせないよう、BS4K と同じく扱う。
export function toVideoFormat(value: string): VideoFormat {
  return value === 'HD' || value === 'SHV' ? value : 'UHD';
}

// original は、ブラウザの中で変換する経路を表す画質の名前。
export const original = 'original';
// decoded は、ブラウザの中でデコードする経路 (#1516) を表す画質の名前。使える端末では、HD の番組の既定の経路にする (#2164)。
export const decoded = 'decoded';
// remuxed は、ブラウザの中で HEVC を詰め替える経路を表す画質の名前。使える端末では、BS4K の番組の既定の経路にする。
export const remuxed = 'remuxed';

// RouteOptions は、画質のメニューに出す経路の指定。
export type RouteOptions = {
  // decode は、ブラウザの中でデコードする経路を選ばせるか。どの視聴の画面でも選ばせ、
  // デコードが追いつかずにほかの経路へ移した後は選ばせない。選ばせるときは、既定の経路にもする (#2164)。
  decode?: boolean;
  // remux は、ブラウザの中で詰め替える経路を選ばせるか (既定は選ばせる)。鳴らせない音声のために移した後は選ばせない。
  remux?: boolean;
};

export type PlaybackRoute =
  | { kind: 'convert' }
  | { kind: 'decode' }
  | { kind: 'remux' }
  | { kind: 'kyusu'; preset: string }
  // unavailable は、再生できないこと。reason は、利用者に示す理由。
  | { kind: 'unavailable'; reason: 'noTranscoder' | 'noPlayer' | 'uhdNoTranscoder' | 'shv' };

// defaultPreset は、kyusu の経路を選んだときの既定の画質。スマートフォンの回線を想定して控えめにする。
const defaultPreset = '720p';
// uhdConvertPreset は、BS4K の映像をそのまま再生できず、ブラウザの中での変換を使える端末 (PC のほか、スマートフォンとタブレットも含む) で、
// kyusu の経路を選んだときの既定の画質。
// 2K の番組ではブラウザの中で変換した元の画質で見られるので、4K の番組でも画質を落としすぎない。
const uhdConvertPreset = '1080p';

// qualities は、画質のメニューに出す選択肢を返す。HD の番組では、先頭が、ブラウザの中での変換 (オリジナル)。
// BS4K の映像は MPEG-2 でないので、ブラウザの中では変換できない。端末が HEVC をそのまま再生できるときだけ、先頭に、ブラウザの中での
// 詰め替えを出し、kyusu の映像を変換しない画質も出す。8K の番組は、どの経路でも再生できない (#806)。
export function qualities(
  capabilities: Capabilities,
  transcoding: Transcoding,
  format: VideoFormat,
  options: RouteOptions = {},
): string[] {
  const list: string[] = [];
  if (format === 'SHV') {
    return list;
  }
  if (format === 'HD' && capabilities.convert) {
    list.push(original);
  }
  if (format === 'HD' && capabilities.decode && options.decode === true) {
    list.push(decoded);
  }
  if (format === 'UHD' && capabilities.hevcUhd && options.remux !== false) {
    list.push(remuxed);
  }
  if (transcoding.available && capabilities.hls) {
    for (const preset of transcoding.presets) {
      if (preset.passthrough) {
        if (format === 'UHD' && capabilities.hevcUhd) {
          list.push(preset.name);
        }
        continue;
      }
      if (preset.codec !== 'HEVC' || capabilities.hevc) {
        list.push(preset.name);
      }
    }
  }

  return list;
}

// chooseRoute は、再生の経路を返す。requested は、利用者が画質のメニューで選んだもの。選べないものなら、既定に戻す。
// 既定では、サーバーに負荷をかけない経路を選ぶ。HD の番組ではブラウザの中でのデコード、使えなければブラウザの中での変換を選ぶ。デコードの方が、端末の CPU を使わないため (#2164)。BS4K の番組ではブラウザの中での詰め替えを選び、使えない端末では kyusu で変換する。
export function chooseRoute(
  capabilities: Capabilities,
  transcoding: Transcoding,
  requested: string | undefined,
  format: VideoFormat,
  options: RouteOptions = {},
): PlaybackRoute {
  if (format === 'SHV') {
    return { kind: 'unavailable', reason: 'shv' };
  }
  const choices = qualities(capabilities, transcoding, format, options);
  if (requested !== undefined && choices.includes(requested)) {
    if (requested === original) {
      return { kind: 'convert' };
    }

    if (requested === remuxed) {
      return { kind: 'remux' };
    }

    return requested === decoded ? { kind: 'decode' } : { kind: 'kyusu', preset: requested };
  }
  if (choices.includes(remuxed)) {
    return { kind: 'remux' };
  }
  if (choices.includes(decoded)) {
    return { kind: 'decode' };
  }
  if (choices.includes(original)) {
    return { kind: 'convert' };
  }
  // ブラウザの中での経路を選べなければ、残りは kyusu の画質だけ。映像を変換しない画質があれば、サーバーに負荷をかけないので先に選ぶ。
  const passthrough = transcoding.presets.find(
    (candidate) => candidate.passthrough && choices.includes(candidate.name),
  );
  if (passthrough !== undefined) {
    return { kind: 'kyusu', preset: passthrough.name };
  }
  const preferred = format === 'UHD' && capabilities.convert ? uhdConvertPreset : defaultPreset;
  const preset = choices.includes(preferred) ? preferred : choices[0];
  if (preset !== undefined) {
    return { kind: 'kyusu', preset };
  }

  // 再生できる経路がない。kyusu がいれば使えるのか、端末が HLS も再生できないのかで、理由を分ける。
  // BS4K の番組は、ブラウザの中で変換できないので、HEVC を再生できない端末では、kyusu がいなければ再生できない。
  if (transcoding.available) {
    return { kind: 'unavailable', reason: 'noPlayer' };
  }

  return { kind: 'unavailable', reason: format === 'UHD' ? 'uhdNoTranscoder' : 'noTranscoder' };
}

// KyusuAudio は、kyusu の HLS に入れる音声。1 は第 1 音声 (主音声)、2 は第 2 音声 (副音声や 2 つ目の音声)。
export type KyusuAudio = 1 | 2;

// hlsURL は、kyusu の HLS のプレイリストの URL を返す。streamUrl は、tenban の TS の URL。
// TS の URL にクエリがあれば、プレイリストの URL の後ろに付け直す。
export function hlsURL(streamUrl: string, preset: string, audio: KyusuAudio): string {
  const [path = '', query] = streamUrl.split('?', 2);
  const playlist = `${path}/hls/${encodeURIComponent(preset)}/${audio}/playlist.m3u8`;

  return query === undefined ? playlist : `${playlist}?${query}`;
}

// serviceIDBase は、Mirakurun のサービス ID を組み立てる基数 (networkId × 100000 + serviceId)。
const serviceIDBase = 100_000;

// DataBroadcastSource は、データ放送の TS を流す配信。serviceId は、TS の program_number で、null なら PAT の最初の番組を選ぶ。
// elapsed を渡したら、録画型の再生元の配信として、読み始めた位置からの放送時刻の経過 (秒) に届くまで、TS を web-bml に渡さない (#2270)。
export type DataBroadcastSource = {
  url: string;
  serviceId: number | null;
  elapsed?: () => number | null;
};

// dataBroadcastSource は、ライブ視聴の TS の URL から、データ放送用のエンドポイントを返す (設計書 7.4)。
// URL の最後の部分が、Mirakurun のサービス ID でなければ null を返す。
export function dataBroadcastSource(streamUrl: string): DataBroadcastSource | null {
  const [path = '', query] = streamUrl.split('?', 2);
  const id = Number(path.split('/').pop());
  if (!Number.isSafeInteger(id) || id <= 0) {
    return null;
  }
  const url = `${path}/data-broadcast`;

  return { url: query === undefined ? url : `${url}?${query}`, serviceId: id % serviceIDBase };
}

// streamPath は、tenban のライブ視聴の TS (GET /internal/streams/services/{id}) の URL。
const streamPath = /^\/internal\/streams\/services\/(\d+)(?:\?(.*))?$/;

// blobPath は、blob: の URL のオリジンの後ろ。UUID だけを受け付ける。読み直すために付けた fragment は外す。
const blobPath = /^([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})(?:#\d*)?$/;

// vodStreamBases は、録画型の再生元の配信の種類。
const vodStreamBases = ['recordings', 'timeshift', 'library'] as const;

// vodStreamPath は、録画型の再生元の TS (GET /internal/streams/{recordings|timeshift|library}/{id}) の URL。
const vodStreamPath =
  /^\/internal\/streams\/(recordings|timeshift|library)\/([A-Za-z0-9_-]+)(?:\?(.*))?$/;

// vodStreamIDs は、録画型の再生元の種類ごとの ID の形。録画は UUID、タイムシフトのバッファはサービス ID、
// ライブラリのファイルは base64url の文字だけを受け付ける。
const vodStreamIDs: Record<(typeof vodStreamBases)[number], RegExp> = {
  recordings: /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/,
  timeshift: /^\d+$/,
  library: /^[A-Za-z0-9_-]+$/,
};

// decodeStreamEndpoint は、url がライブ視聴か録画型の再生元 (録画、タイムシフトのバッファ、ライブラリのファイル) の TS か、
// 同じオリジンの blob: (端末に保存した録画) なら、読みに行く URL を返す。ほかの先なら null を返す。origin は、このページのオリジン。
// ブラウザの中でデコードする経路と詰め替える経路の worker は、受け取った URL をそのまま読まずに、決まったパスへ組み直し、
// ほかのホストやパスを読まないようにする。録画型の再生元は、シークした位置から読み直すので、start=秒 を付けたまま読む (#2166)。
export function decodeStreamEndpoint(
  url: string,
  origin: string | null = globalThis.location?.origin ?? null,
): string | null {
  // 端末に保存した録画は、ページが作った blob: の URL で渡す (#2166)。ほかのオリジンの blob: は読まない。
  // 受け取った URL はそのまま読まず、このページのオリジンと、URL の中の UUID から組み直す。
  if (origin !== null && origin !== 'null' && url.startsWith(`blob:${origin}/`)) {
    const blob = blobPath.exec(url.slice(`blob:${origin}/`.length));
    if (blob === null) {
      return null;
    }
    const [, id = ''] = blob;

    return `blob:${origin}/${encodeURIComponent(id)}`;
  }
  // 静的なデモ (#832) では、どの局もデモの映像を流すので、その URL も読む (#2157)。
  // 条件は import.meta.env.MODE を直に書き、通常のビルドでは定数の比較として消す。
  if (import.meta.env.MODE === 'demo') {
    const separator = url.indexOf('?');
    const path = separator === -1 ? url : url.slice(0, separator);
    const demo = [demoStreamURL, demoUhdStreamURL].find((candidate) => candidate === path);
    if (demo !== undefined) {
      return separator === -1 ? demo : `${demo}${url.slice(separator)}`;
    }
  }
  const live = streamPath.exec(url);
  if (live !== null) {
    const [, id = '', query] = live;
    const path = `/internal/streams/services/${encodeURIComponent(id)}`;

    return query === undefined ? path : `${path}?${query}`;
  }
  const vod = vodStreamPath.exec(url);
  if (vod !== null) {
    const [, kind = '', id = '', query] = vod;
    // 種類は、受け取った文字列を URL に入れず、決まった名前から選ぶ。
    const base = vodStreamBases.find((candidate) => candidate === kind);
    if (base === undefined || !vodStreamIDs[base].test(id)) {
      return null;
    }
    const path = `/internal/streams/${base}/${encodeURIComponent(id)}`;
    // 問い合わせはそのまま渡さず、読み始める位置 (start) と、タイムシフトのバッファの番組の始まり (from) だけを組み直す。
    const params = vodStreamQuery(query);

    return params === '' ? path : `${path}?${params}`;
  }

  return null;
}

// dataBroadcastPath は、tenban のデータ放送用のエンドポイント (GET /internal/streams/services/{id}/data-broadcast) の URL。
const dataBroadcastPath = /^\/internal\/streams\/services\/(\d+)\/data-broadcast(?:\?(.*))?$/;

// vodDataBroadcastPath は、録画型の再生元のデータ放送用のエンドポイント
// (GET /internal/streams/{recordings|timeshift|library}/{id}/data-broadcast、#2270) の URL。
const vodDataBroadcastPath =
  /^\/internal\/streams\/(recordings|timeshift|library)\/([A-Za-z0-9_-]+)\/data-broadcast(?:\?(.*))?$/;

// vodDataBroadcastURL は、録画型の再生元の映像の配信 streamUrl から、start 秒の位置から読むデータ放送の配信の URL を作る。
export function vodDataBroadcastURL(streamUrl: string, start: number): string {
  const [path = '', query] = streamUrl.split('?', 2);
  const params = new URLSearchParams(query);
  params.set('start', start.toFixed(1));

  return `${path}/data-broadcast?${params.toString()}`;
}

// rfc3339 は、URL に入れる放送の時刻 (タイムシフトのバッファの番組の始まりなど) に使う日時の文字。
export const rfc3339 = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/;

// vodStreamQuery は、録画型の再生元の配信とデータ放送の配信に渡す問い合わせを、読み始める位置 (start) と、
// タイムシフトのバッファの番組の始まり (from) だけで組み直す。受け取った問い合わせは、そのまま渡さない。
function vodStreamQuery(query: string | undefined): string {
  const given = new URLSearchParams(query?.split('#', 1)[0] ?? '');
  const params = new URLSearchParams();
  // 番組の始まりは、受け取った文字列を渡さず、日時として読んでから書き直す。
  const from = given.get('from');
  const fromTime = from !== null && rfc3339.test(from) ? Date.parse(from) : Number.NaN;
  if (Number.isFinite(fromTime)) {
    params.set('from', new Date(fromTime).toISOString());
  }
  const start = Number(given.get('start') ?? Number.NaN);
  if (Number.isFinite(start) && start >= 0) {
    params.set('start', start.toFixed(1));
  }

  return params.toString();
}

// dataBroadcastEndpoint は、url が tenban のデータ放送用のエンドポイントなら、読みに行く URL を返す。ほかの先なら null を返す。
// データ放送の Web Worker は、受け取った URL をそのまま読まずに、決まったパスへ組み直し、ほかのホストやパスを読まないようにする。
export function dataBroadcastEndpoint(url: string): string | null {
  const vod = vodDataBroadcastPath.exec(url);
  if (vod !== null) {
    const [, kind = '', id = '', query] = vod;
    // 種類は、受け取った文字列を URL に入れず、決まった名前から選ぶ。
    const base = vodStreamBases.find((candidate) => candidate === kind);
    if (base === undefined) {
      return null;
    }
    const path = `/internal/streams/${base}/${encodeURIComponent(id)}/data-broadcast`;
    const params = vodStreamQuery(query);

    return params === '' ? path : `${path}?${params}`;
  }
  const match = dataBroadcastPath.exec(url);
  if (match === null) {
    return null;
  }
  const [, id = '', query] = match;
  const path = `/internal/streams/services/${encodeURIComponent(id)}/data-broadcast`;

  return query === undefined ? path : `${path}?${query}`;
}
