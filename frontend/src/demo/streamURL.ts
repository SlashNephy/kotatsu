// demoStreamURL は、デモの映像 (64 秒の合成の映像) の URL。ライブ視聴と録画の再生で、2K の局と録画はどれもこれを流す。
// ブラウザの中でデコードする経路の worker も読むので、デモのデータとは別のファイルに置き、worker にデモのデータを含めない (#2157)。
export const demoStreamURL = `${import.meta.env.BASE_URL}demo/stream.m2ts`;

// demoUhdStreamURL は、4K の局と録画で流す映像 (BS4K と同じ形式の HEVC) の URL。
// 画面は、この後ろに kyusu の HLS のパスを付けて読み、Service Worker (demo/stream-sw.js) がプレイリストとセグメントを返す。
export const demoUhdStreamURL = `${import.meta.env.BASE_URL}demo/stream-uhd.m2ts`;
