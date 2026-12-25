import { useEffect, useRef, useInsertionEffect } from 'react';
import { graphql, useMutation } from 'react-relay';

import type { usePlaybackReporterMutation } from './__generated__/usePlaybackReporterMutation.graphql';
import { requestBody } from '../relay/requestBody';
import { browserStorage } from '../yunomi/volume';
import { loadRecordOnDevice, useRecordOnDevice } from './recordOnDevice';
import type { PlayerMedia } from '../yunomi/playerMedia';

// sampleInterval は、再生した区間を確認する間隔 (ミリ秒)。
const sampleInterval = 1_000;
// reportInterval は、再生した区間をサーバーに送る間隔 (ミリ秒、付録 A)。
export const reportInterval = 30_000;
// slackMs は、1 回の確認で、放送の時刻が壁の時計より進んでもよい余裕 (ミリ秒)。タイマーの遅れを見込む。
// これより大きく進んだら、シークしたものとして、区間を切る。
const slackMs = 1_500;
// minIntervalMs は、送る区間の長さの下限 (ミリ秒)。
const minIntervalMs = 1_000;
// maxPending は、送れずにバッファに保持しておく区間の数の上限。サーバーが受け付ける数 (100) より少なくする。
const maxPending = 50;

// libraryFileId は、ライブラリのファイルの ID (#2930)。サーバーは、ファイルの中の番組の放送時間で記録する。
export type PlaybackTarget =
  | { serviceId: string }
  | { recordingId: string }
  | { libraryFileId: string };

export type PlayedInterval = { from: number; to: number };

// TrackedInterval は、集めている区間。delivered は、サーバーに送り届けた終わりの時刻。まだ送り届けていなければ null。
type TrackedInterval = PlayedInterval & { delivered: number | null };

// PendingReport は、サーバーに送る区間。送り届けたら PlaybackTracker の acknowledge に渡す。
type PendingReport = {
  intervals: PlayedInterval[];
  // closed は、送る閉じた区間の、最後の次の通し番号。
  closed: number;
  // ongoing は、続いている区間。送らなければ null。
  ongoing: { interval: TrackedInterval; to: number } | null;
};

// forgetEvent は、見たエピソードを取り消したことを、同じタブのプレイヤーに通知するイベント。
const forgetEvent = 'kotatsu:forget-delivered-playback';

// forgetDeliveredPlayback は、再生中のプレイヤーに、送り届けた区間を送り直させない。見たエピソードを取り消すときに呼ぶ (設計書 3.9)。
export function forgetDeliveredPlayback(): void {
  window.dispatchEvent(new Event(forgetEvent));
}

const isLongEnough = (interval: PlayedInterval) => interval.to - interval.from >= minIntervalMs;

// PlaybackTracker は、プレイヤーが実際に再生した、放送の時刻の区間を集める (#927)。
// 再生位置ではなく、確認するたびに、映像の時刻が進み、放送の時刻が壁の時計と同じくらい進んだ分だけを、再生したものとして足す。
// 一時停止している間は進まず、シークで飛んだ分は区間を切るので、最後までシークしただけでは数えない。
export class PlaybackTracker {
  private closed: TrackedInterval[] = [];
  // first は、closed の先頭の区間の通し番号。閉じた区間に、閉じた順に 0 から番号を振る。
  // 上限を超えて古い区間を破棄しても、送った区間がどこまでかを番号で分かるようにする (#1418)。
  private first = 0;
  private current: TrackedInterval | null = null;
  private last: { wall: number; at: number; media: number } | null = null;

  // sample は、壁の時計 wall の時点で、放送の時刻 at の場面を出していて、映像の時刻が media (秒) であることを記録する。
  // playing は、再生中かどうか。rate は、再生の速さ。
  sample(wall: number, at: number | null, media: number, playing: boolean, rate: number): void {
    const last = this.last;
    this.last = at === null ? null : { wall, at, media };
    if (at === null || last === null) {
      this.close();

      return;
    }
    const advanced = at - last.at;
    const allowed = (wall - last.wall) * Math.max(rate, 1) + slackMs;
    // 映像が進んでいない (止まっている、読み込みを待っている) か、放送の時刻が戻ったか飛んだら、区間を切る。
    if (!playing || media <= last.media || advanced <= 0 || advanced > allowed) {
      this.close();

      return;
    }
    if (this.current === null) {
      this.current = { from: last.at, to: at, delivered: null };
    } else {
      this.current.to = at;
    }
  }

  // pending は、まだ送り届けていない区間と、続いている区間を返す。サーバーは区間を重ねずにまとめるので、送り直してもよい。
  // 続いている区間を始まりから送り直すのは、再生の途中で番組がエピソードに結びついたときに、それまでに見た分も数えるため。
  // 1 秒に満たない区間は送らない。
  pending(): PendingReport {
    const current = this.current;
    const tracked = current === null ? this.closed : [...this.closed, current];

    return {
      intervals: tracked.filter(isLongEnough).map(({ from, to }) => ({ from, to })),
      closed: this.first + this.closed.length,
      ongoing:
        current !== null && isLongEnough(current) ? { interval: current, to: current.to } : null,
    };
  }

  // acknowledge は、送り届けた閉じた区間 (通し番号が closed より前のもの) を破棄する。続いている区間は、伸び続けるので残す。
  // 送っている間に上限を超えて古い区間を破棄していても、その後に閉じた区間は破棄しない。
  acknowledge({ closed, ongoing }: PendingReport): void {
    const count = Math.min(Math.max(closed - this.first, 0), this.closed.length);
    this.closed = this.closed.slice(count);
    this.first += count;
    if (ongoing !== null) {
      // 送っている間に閉じた区間も同じオブジェクトなので、どこまで送り届けたかが残る。
      ongoing.interval.delivered = ongoing.to;
    }
  }

  // forgetDelivered は、続いている区間から、送り届けた分を除く。サーバーは区間の端を秒にそろえるので、秒に切り捨てたところから続ける。
  forgetDelivered(): void {
    for (const interval of this.current === null ? this.closed : [...this.closed, this.current]) {
      if (interval.delivered !== null) {
        interval.from = Math.max(interval.from, Math.floor(interval.delivered / 1_000) * 1_000);
      }
    }
  }

  private close(): void {
    if (this.current !== null && isLongEnough(this.current)) {
      this.closed.push(this.current);
      // 送れない間にたまりすぎたら、古いものから破棄する。
      if (this.closed.length > maxPending) {
        this.first += this.closed.length - maxPending;
        this.closed = this.closed.slice(-maxPending);
      }
    }
    this.current = null;
  }
}

const mutation = graphql`
  mutation usePlaybackReporterMutation(
    $serviceId: ID
    $recordingId: ID
    $libraryFileId: ID
    $intervals: [PlaybackIntervalInput!]!
    $anime: Boolean!
    $drama: Boolean!
  ) {
    reportAnimePlayback(
      serviceId: $serviceId
      recordingId: $recordingId
      libraryFileId: $libraryFileId
      intervals: $intervals
      anime: $anime
      drama: $drama
    )
  }
`;

// RecordOnDevice は、この端末で見たアニメと見たドラマを記録するか (#1283、#1649)。
type RecordOnDevice = { anime: boolean; drama: boolean };

function variablesOf(target: PlaybackTarget, intervals: PlayedInterval[], record: RecordOnDevice) {
  return {
    anime: record.anime,
    drama: record.drama,
    serviceId: 'serviceId' in target ? target.serviceId : null,
    recordingId: 'recordingId' in target ? target.recordingId : null,
    libraryFileId: 'libraryFileId' in target ? target.libraryFileId : null,
    intervals: intervals.map((interval) => ({
      from: new Date(interval.from).toISOString(),
      to: new Date(interval.to).toISOString(),
    })),
  };
}

// usePlaybackReporter は、ライブ視聴、録画とライブラリのファイル (#2930) の再生で、実際に再生した区間を、しばらくごとと、画面を閉じるときにサーバーへ送る (#927)。
// サーバーは、番組の長さの一定の割合を見たら、Annict と AniList に記録する。broadcastAt は、いま出している場面の放送の時刻
// (Unix ミリ秒) を返す。分からなければ null を返す。記録の対象でないとサーバーが答えたら、この画面では送るのをやめる。
// この端末で見たアニメも見たドラマも記録しない設定 (#1283、#1649) にしていれば、区間を集めず、何も送らない。
// どちらかだけを記録する設定なら、記録しないほうをサーバーに伝え、サーバーはそちらを記録しない。
export function usePlaybackReporter(
  target: PlaybackTarget | null,
  media: PlayerMedia | null,
  broadcastAt: () => number | null,
): void {
  const [commit] = useMutation<usePlaybackReporterMutation>(mutation);
  const [recordAnime] = useRecordOnDevice('anime');
  const [recordDrama] = useRecordOnDevice('drama');
  const broadcastAtRef = useRef(broadcastAt);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    broadcastAtRef.current = broadcastAt;
  });
  const targetKey = target === null ? null : JSON.stringify(target);

  useEffect(() => {
    if (targetKey === null || media === null || (!recordAnime && !recordDrama)) {
      return;
    }
    const record: RecordOnDevice = { anime: recordAnime, drama: recordDrama };
    const reportTarget = JSON.parse(targetKey) as PlaybackTarget;
    const tracker = new PlaybackTracker();
    // stopped は、記録の対象でないとサーバーが答えたかどうか。
    let stopped = false;
    let sending = false;
    // forgetSending は、送っている報告も、届いたら忘れるかどうか。送っている間に見たエピソードを取り消したときに true にする。
    let forgetSending = false;
    const sample = () =>
      tracker.sample(
        Date.now(),
        broadcastAtRef.current(),
        media.currentTime,
        !media.paused && !media.seeking,
        media.playbackRate,
      );
    const report = () => {
      const pending = tracker.pending();
      if (stopped || sending || pending.intervals.length === 0) {
        return;
      }
      sending = true;
      commit({
        variables: variablesOf(reportTarget, pending.intervals, record),
        onCompleted: (response) => {
          sending = false;
          tracker.acknowledge(pending);
          if (forgetSending) {
            forgetSending = false;
            tracker.forgetDelivered();
          }
          stopped = !response.reportAnimePlayback;
        },
        // 送れなくても再生は続ける。区間は残しておき、次に送る。
        onError: () => {
          sending = false;
          forgetSending = false;
        },
      });
    };
    const sampler = setInterval(sample, sampleInterval);
    const reporter = setInterval(report, reportInterval);
    // タブを閉じるときは、ページが消えても届くよう、keepalive の要求で送る。
    const onPageHide = () => {
      sample();
      const { intervals } = tracker.pending();
      if (stopped || intervals.length === 0) {
        return;
      }
      void fetch('/internal/graphql', {
        method: 'POST',
        keepalive: true,
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: requestBody(mutation, variablesOf(reportTarget, intervals, record)),
      }).catch(() => {});
    };
    window.addEventListener('pagehide', onPageHide);
    // 見たエピソードを取り消すと、サーバーは見た区間を消す。続いている区間を始まりから送り直すと、次の報告だけで割合に届いて元に戻る。
    const onForget = () => {
      forgetSending = sending;
      tracker.forgetDelivered();
    };
    window.addEventListener(forgetEvent, onForget);

    return () => {
      window.removeEventListener('pagehide', onPageHide);
      window.removeEventListener(forgetEvent, onForget);
      clearInterval(sampler);
      clearInterval(reporter);
      // この端末で記録しない設定に切り替えたときは、それまでに集めた区間も、記録しないと決めたほうには送らない。
      record.anime = record.anime && loadRecordOnDevice(browserStorage(), 'anime');
      record.drama = record.drama && loadRecordOnDevice(browserStorage(), 'drama');
      if (!record.anime && !record.drama) {
        return;
      }
      sample();
      report();
    };
  }, [targetKey, media, commit, recordAnime, recordDrama]);
}
