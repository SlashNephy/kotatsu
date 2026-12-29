import type Hls from 'hls.js';

// segmentSeconds は、kyusu の仮想 HLS の、番号 1 つ分の時間 (秒)。番号は、起点から 2 秒ずつの枠で数える (設計書 7.3)。
const segmentSeconds = 2;
// haveEnoughData は、video の readyState のうち、続けて再生できる状態の値 (HTMLMediaElement.HAVE_ENOUGH_DATA)。
const haveEnoughData = 4;

// followSlidingPlaylist は、タイムシフトの古いチャンクを破棄して先頭のセグメントが消えた仮想 HLS を、起点からの時刻で再生させる (設計書 5.7)。
// start は、読み始める位置 (秒)。instance にプレイリストを読ませる前に呼ぶ。返した関数で、video から外す。
//
// - hls.js は、初めて読んだプレイリストの先頭を時刻 0 に置く。先頭が消えていると、消えた長さだけ位置がずれるので、
//   先頭のセグメントの番号から時刻を求めて置き直す。
// - hls.js は、プレイリストの先頭より前へシークすると、ライブの端へ移す。残った先頭へ移して、そこから続ける。
export function followSlidingPlaylist(
  instance: Hls,
  events: typeof Hls.Events,
  video: HTMLVideoElement,
  start: number,
): () => void {
  // first は、プレイリストに残っている先頭の時刻 (秒)。
  let first = 0;
  instance.on(events.MANIFEST_LOADED, (_event, data) => {
    const details = data.levels[0]?.details;
    if (details === undefined || details.startSN === 0) {
      return;
    }
    first = details.startSN * segmentSeconds;
    for (const fragment of details.fragments) {
      fragment.setStart(fragment.start + first);
    }
    if (start < first) {
      instance.startLoad(first);
    }
  });
  // 見ている位置より先まで消えたときは、読み込んだ分を再生し終えてから移る。hls.js は、このイベントを処理した直後に
  // 今の位置を確認してライブの端へ移すので、その前に移す。
  instance.on(events.LEVEL_UPDATED, (_event, data) => {
    first = data.details.fragmentStart;
    if (
      instance.hasEnoughToStart &&
      video.readyState > 0 &&
      video.readyState < haveEnoughData &&
      video.currentTime < first
    ) {
      video.currentTime = first;
    }
  });
  const onSeeking = () => {
    if (video.currentTime < first && !isBuffered(video, video.currentTime)) {
      video.currentTime = first;
    }
  };
  video.addEventListener('seeking', onSeeking);

  return () => video.removeEventListener('seeking', onSeeking);
}

// isBuffered は、video が時刻 at (秒) を読み込んでいるかどうかを返す。
function isBuffered(video: HTMLVideoElement, at: number): boolean {
  const { buffered } = video;
  for (let i = 0; i < buffered.length; i++) {
    if (buffered.start(i) <= at && at < buffered.end(i)) {
      return true;
    }
  }

  return false;
}
