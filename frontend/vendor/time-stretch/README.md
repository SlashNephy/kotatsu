# 音の伸び縮み

ブラウザ内でデコードする経路（設計書 7.2）で、音程を保ったまま、音を再生の速さに合わせて伸び縮みさせる処理（WSOLA）です。TypeScript のソースのまま使い、ビルドはしません。

## ソースの取り込み元

`src/stretch.ts`と`src/resample.ts`は、[otya128/mpeg2toh264](https://github.com/otya128/mpeg2toh264)のフォークのsoraneoumi/mpeg2toh264の`packages/player/src/sound/`から、手を加えずに取り込みました（commit [`ee8e1da`](https://github.com/tsukumijima/mpeg2toh264/commit/ee8e1da59d76f17fc540a9440ceb0e83bddfa02d)、MIT）。
取り込んだ範囲を書いたのは、SoraneOumiさんです（フォークのコミットの履歴から）。
フォークのリポジトリは見られなくなったので、上流は追わず、ここのソースを直接修正します。
`src/resample.ts`は、`src/stretch.ts`が使う`FrameSource`と`copyFrames`のために、ファイルごと取り込みました。
