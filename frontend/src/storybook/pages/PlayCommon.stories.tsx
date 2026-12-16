import { Anchor, Box, Paper, Stack } from '@mantine/core';
import type { Meta, StoryObj } from '@storybook/react-vite';
import { screen, userEvent } from 'storybook/test';

import type { DemoRoot } from '../../demo';
import { CommentList } from '../../jikkyo/CommentList';
import { AutoCaptionsHeader, type AutoCaptionsValue } from '../../recordings/AutoCaptions';
import { GraphQLRequestError } from '../../relay/requestError';
import {
  asViewer,
  endedRecording,
  merge,
  minutesAgo,
  recordingsWith,
  withStorage,
} from '../conditions';
import { failing, firstRecordingPath, holdAll, PageStory } from '../PageStory';

// どの視聴の画面でも同じ見え方になる表示 (#2835)。録画、タイムシフト、ライブラリのファイル、端末に保存した録画の再生は同じプレイヤー
// (VodPlayer) で描くので、録画の再生の画面で代表させて 1 回だけ並べる。その画面にしかない表示は、画面ごとの Story に置く。
// 読み込みの様子、説明の開閉、再生を始める位置、CM の区間、字幕の自動生成、映像を読めないとき、再生の経路を並べる。
// いちばん新しい録画を、放送を終えた録画にして開く。
const meta = {
  title: '再生',
  component: PageStory,
  args: { url: firstRecordingPath('/play/recording/:id') },
  parameters: { layout: 'fullscreen' },
  // 音を出さず、放送の字幕で開く。
  beforeEach: () =>
    withStorage({
      'kotatsu.player.volume': JSON.stringify({ volume: 0, muted: true }),
      'kotatsu.player.captionTrack': 'broadcast',
    }),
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

// captionsStatus は、字幕の自動生成の状態。
const captionsStatus = (patch: Partial<AutoCaptionsValue>): AutoCaptionsValue => ({
  state: 'NOT_GENERATED',
  generatedAt: null,
  model: null,
  count: 0,
  progress: null,
  ...patch,
});

// autoTrack は、字幕の種類に「自動生成」を選んだ端末で開く。
const autoTrack = () =>
  withStorage({
    'kotatsu.player.volume': JSON.stringify({ volume: 0, muted: true }),
    'kotatsu.player.captionTrack': 'auto',
  });

// generated は、字幕を生成し終えた録画。10 分の位置から再生し、それまでの長い一覧を出す。
const generated = recordingsWith({
  ...endedRecording,
  watchPositionMs: 10 * 60_000,
  autoCaptions: Array.from({ length: 120 }, (_, index) => ({
    from: minutesAgo(90 - index / 6),
    to: minutesAgo(90 - index / 6 - 0.1),
    text:
      index % 2 === 0
        ? 'こたつ山のふもとから、けさの様子をお伝えします'
        : '空気は冷たく、畑には霜が降りています',
  })),
  autoCaptionsStatus: captionsStatus({
    state: 'GENERATED',
    count: 120,
    generatedAt: minutesAgo(30),
    model: 'whisper-small',
  }),
});

// 字幕の枠で「自動生成」を選んでいるとき。映像にも一覧にも自動生成の字幕を出し、一覧の先頭に生成の状態を出す。
export const AutoCaptions: Story = { args: { overrides: generated }, beforeEach: autoTrack };

// 初めて字幕を生成している間。まだ字幕がなくても、「自動生成」の側で進み具合を見られる。
export const CaptionsGenerating: Story = {
  args: {
    overrides: recordingsWith({
      ...endedRecording,
      autoCaptionsStatus: captionsStatus({
        state: 'RUNNING',
        progress: { ratio: 0.42, remainingSeconds: 180 },
      }),
    }),
  },
  beforeEach: autoTrack,
};

// 一覧の先頭に出す、自動生成の字幕の状態 (部品だけを、枠と同じ幅ですべて並べる)。
export const CaptionsStates: Story = {
  render: () => (
    <Stack p="md" w={400}>
      {[
        captionsStatus({ state: 'QUEUED' }),
        captionsStatus({ state: 'RUNNING', progress: { ratio: 0.42, remainingSeconds: 180 } }),
        captionsStatus({
          state: 'GENERATED',
          count: 120,
          generatedAt: minutesAgo(30),
          model: 'whisper-small',
        }),
        captionsStatus({ state: 'FAILED' }),
        captionsStatus({ state: 'NOT_CONFIGURED' }),
      ].map((status) => (
        <Paper key={status.state} withBorder p="xs">
          <AutoCaptionsHeader
            control={{
              status,
              settingsLink: <Anchor size="sm">録画の既定値の画面でモデルを置く</Anchor>,
              onGenerate: () => {},
              requesting: false,
              failed: false,
            }}
          />
        </Paper>
      ))}
    </Stack>
  ),
};

// 実況のコメントの一覧 (部品だけを、枠と同じ幅で出す)。複数の行になるコメントでも、時刻は 1 行目の位置に置く。
export const JikkyoComments: Story = {
  render: () => (
    <Box p="md" w={400}>
      <Paper withBorder radius="md">
        <CommentList
          rows={[
            { key: 1, label: '21:00:03', content: 'はじまった', userId: 'a' },
            {
              key: 2,
              label: '21:00:05',
              content:
                'こたつから出られないまま最終回を迎えてしまった。みかんを食べながらゆっくり見ることにする',
              userId: 'b',
            },
            { key: 3, label: '21:00:08', content: 'みかんおいしい', userId: 'c' },
          ]}
          onMuteUser={() => {}}
        />
      </Paper>
    </Box>
  ),
};

// openMoreActions は、番組名の横の「そのほかの操作」のメニューを開く。
const openMoreActions: Story['play'] = async ({ canvas }) => {
  await userEvent.click(await canvas.findByRole('button', { name: 'そのほかの操作' }));
  await screen.findByRole('menu');
};

// requestable は、字幕の生成を頼むと、生成を待っている状態に変わる録画。
const requestable = (root: DemoRoot) => {
  let requested = false;

  return {
    ...recordingsWith(() => ({
      ...endedRecording,
      autoCaptionsStatus: captionsStatus(requested ? { state: 'QUEUED' } : {}),
    }))(root),
    generateRecordingCaptions: () => {
      requested = true;

      return true;
    },
  };
};

// そのほかの操作のメニュー。字幕をまだ生成していなければ、生成を頼む項目を出す。頼むと、待っていることを出す。
export const MoreActions: Story = {
  args: { overrides: requestable },
  play: openMoreActions,
};

// 字幕を生成し終えたときのメニュー (再生成を頼む項目に変わる)。
export const MoreActionsGenerated: Story = {
  args: { overrides: generated },
  play: openMoreActions,
};

// 視聴だけのユーザーのメニュー (字幕の生成を頼む項目を出さない)。
export const MoreActionsAsViewer: Story = {
  args: { overrides: merge(recordingsWith(endedRecording), asViewer('VIEWER')) },
  play: openMoreActions,
};

// 字幕の生成を頼めなかったとき。
export const GenerateCaptionsFailed: Story = {
  args: {
    overrides: merge(recordingsWith(endedRecording), () => ({
      generateRecordingCaptions: failing(),
    })),
  },
  play: async (context) => {
    await openMoreActions(context);
    await userEvent.click(await screen.findByRole('menuitem', { name: '自動字幕を生成する' }));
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
