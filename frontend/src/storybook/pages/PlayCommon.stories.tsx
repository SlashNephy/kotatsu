import type { Meta, StoryObj } from '@storybook/react-vite';
import { userEvent, within } from 'storybook/test';

import { GraphQLRequestError } from '../../relay/requestError';
import { endedRecording, merge, minutesAgo, recordingsWith, withStorage } from '../conditions';
import { firstRecordingPath, holdAll, PageStory } from '../PageStory';

// どの視聴の画面でも同じ見え方になる表示 (#2835)。録画、タイムシフト、ライブラリのファイル、端末に保存した録画の再生は同じプレイヤー
// (VodPlayer) で描くので、録画の再生の画面で代表させて 1 回だけ並べる。その画面にしかない表示は、画面ごとの Story に置く。
// 読み込みの様子、説明の開閉、再生を始める位置、CM の区間、自動生成の字幕、映像を読めないとき、再生の経路を並べる。
// いちばん新しい録画を、放送を終えた録画にして開く。
const meta = {
  title: '再生',
  component: PageStory,
  args: { url: firstRecordingPath('/play/recording/:id') },
  parameters: { layout: 'fullscreen' },
  // 音を出さない。
  beforeEach: () =>
    withStorage({ 'kotatsu.player.volume': JSON.stringify({ volume: 0, muted: true }) }),
} satisfies Meta<typeof PageStory>;

export default meta;

type Story = StoryObj<typeof meta>;

export const Loading: Story = { args: { hold: holdAll } };

// rejecting は、録画の読み込みを error で失敗させる。hold の中で投げると、Relay に失敗として届く。
const rejecting = (error: GraphQLRequestError) => (operation: { name: string }) => {
  if (operation.name === 'RecordingIdPlayQuery') {
    throw error;
  }

  return false;
};

// 録画の情報を読み込めないとき。
export const LoadFailed: Story = {
  args: { hold: rejecting(new GraphQLRequestError('the demo server failed', 500, undefined)) },
};

// ログインしていないとき (共有された URL を開いた)。
export const SignedOut: Story = {
  args: { hold: rejecting(new GraphQLRequestError('unauthenticated', 401, 'UNAUTHENTICATED')) },
};

// longDescription は、説明が 3 行に収まらず、番組の詳細もある録画。
const longDescription = recordingsWith({
  ...endedRecording,
  description:
    '山あいの小さな町で、こたつを囲んで冬を越す家族の一年を追います。春は畑を耕し、夏は川で魚をとり、秋は裏山で栗を拾います。' +
    '雪が積もると、家族はこたつに集まり、みかんを食べながらその年の出来事を話します。祖父が作り続けてきた木のやぐらは、' +
    '今年、孫の手で作り直されることになりました。道具の使い方を一から教わる孫と、口数の少ない祖父の、ひと冬の作業を記録しました。' +
    '完成したこたつに最初に入るのは誰か。家族が選んだのは、町を離れて暮らす娘の帰りを待つことでした。' +
    '大みそかの夜、最終のバスで帰ってきた娘を迎え、家族は一年ぶりに全員でこたつを囲みます。年が明けると、町では古いこたつを持ち寄る市が立ち、' +
    '祖父のやぐらを使い続けてきた人たちが集まります。修理しながら使われてきたこたつと、その持ち主の話も紹介します。',
  extended: [
    { heading: '出演者', text: '【語り】こたつ みかん' },
    { heading: '番組のホームページ', text: 'https://example.com/kotatsu' },
  ],
});

// 説明が長く、3 行で切れているとき。
export const LongDescription: Story = { args: { overrides: longDescription } };

// 「もっと見る」で、説明の続きと番組の詳細を開いたとき。
export const DescriptionOpened: Story = {
  args: { overrides: longDescription },
  play: async ({ canvas }) => {
    await userEvent.click(await canvas.findByRole('button', { name: 'もっと見る' }));
  },
};

// 前回の続き (5 分) から再生するとき。
export const Resumed: Story = {
  args: { overrides: recordingsWith({ ...endedRecording, watchPositionMs: 5 * 60_000 }) },
};

// URL の位置 (2 分) から再生するとき。
export const StartAt: Story = {
  args: {
    overrides: recordingsWith(endedRecording),
    url: firstRecordingPath('/play/recording/:id?t=120'),
  },
};

// 再生の始まりが CM の区間のとき。CM を飛ばすボタンを出す。
const inCm = recordingsWith({
  ...endedRecording,
  cmSections: [{ from: minutesAgo(90), to: minutesAgo(89) }],
});

export const InCm: Story = { args: { overrides: inCm } };

// CM を自動で飛ばす設定で、始まりの CM を飛ばして再生するとき。
export const InCmAutoSkip: Story = {
  args: { overrides: inCm },
  beforeEach: () =>
    withStorage({
      'kotatsu.player.volume': JSON.stringify({ volume: 0, muted: true }),
      'kotatsu.player.cmAutoSkip': 'true',
    }),
};

// 自動生成の字幕を選んで出しているとき。
export const AutoCaptions: Story = {
  args: {
    overrides: recordingsWith({
      ...endedRecording,
      autoCaptions: [
        {
          from: minutesAgo(90),
          to: minutesAgo(89.9),
          text: 'こたつ山のふもとから、けさの様子をお伝えします',
        },
        {
          from: minutesAgo(89.9),
          to: minutesAgo(89.8),
          text: '空気は冷たく、畑には霜が降りています',
        },
      ],
    }),
  },
  play: async ({ canvas }) => {
    await userEvent.click(await canvas.findByRole('button', { name: '設定' }, { timeout: 20_000 }));
    const menu = within(document.body);
    await userEvent.click(await menu.findByRole('combobox', { name: '字幕の種類' }));
    await userEvent.click(await menu.findByRole('option', { name: '自動生成' }));
  },
};

// 録画の映像を読めないとき。
export const PlaybackError: Story = {
  args: { overrides: recordingsWith({ ...endedRecording, streamUrl: '/demo/missing.m2ts' }) },
};

// kyusu がいて、変換した HLS で再生するとき (Storybook には kyusu がないので、映像は届かない)。
export const KyusuRoute: Story = {
  args: {
    overrides: merge(recordingsWith(endedRecording), () => ({
      transcoding: () => ({
        available: true,
        presets: [{ name: '720p', codec: 'H264', passthrough: false, videoBitrate: 3_000_000 }],
      }),
    })),
  },
  beforeEach: () =>
    withStorage({
      'kotatsu.player.volume': JSON.stringify({ volume: 0, muted: true }),
      'kotatsu.player.quality': '720p',
    }),
};

// BS4K の録画で、kyusu がいないとき (ブラウザの中では変換できない)。
export const UnavailableUHD: Story = {
  args: { overrides: recordingsWith({ ...endedRecording, videoFormat: 'UHD' }) },
};
