// playFromLead は、撮った場面から再生するとき、撮った位置から戻す長さ (秒)。
// 字幕は出し始めるときに届くので、撮った位置から始めると、その前から出ていた字幕が出ない。少し前から始めて、字幕を受け取る (#2442)。
const playFromLead = 5;

// playFromStart は、録画の再生位置 position (秒) で撮ったキャプチャを、撮った場面から再生するときに始める位置 (秒) を返す。
// 撮った位置から playFromLead 秒戻し、録画の始まりより前にはしない。
export function playFromStart(position: number): number {
  return Math.max(0, Math.floor(position - playFromLead));
}
