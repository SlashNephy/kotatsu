import type { Meta, StoryObj } from '@storybook/react-vite';

import { demoStreamURL } from '../../demo/streamURL';
import { endedRecording, recordingsWith, withStorage } from '../conditions';
import { firstRecordingPath, PageStory } from '../PageStory';

// 録画の再生 (/play/recording/$recordingId) の画面のうち、録画だけの表示 (#2056)。静的なデモと同じ Service Worker で、デモの映像を流す。
// ほかの画面と同じ表示は「再生」の直下に置く。いちばん新しい録画を、放送を終えた録画にして開く。
const meta = {
  title: '再生/録画',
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

// ルールで録った録画。右のカラムに、同じルールの録画の一覧を出す。
export const Default: Story = {
  args: {
    overrides: recordingsWith({
      ...endedRecording,
      rule: { id: 'Rule:1', name: 'こたつ探偵' },
      ruleName: 'こたつ探偵',
    }),
  },
};

// もとのルールがない録画。同じルールの録画の一覧を出さない。
export const WithoutRule: Story = {
  args: { overrides: recordingsWith({ ...endedRecording, rule: null, ruleName: null }) },
};

// TS のファイルがなく、変換した MP4 だけの録画。録画の画面へ案内する。
export const OtherFilesOnly: Story = {
  args: {
    overrides: recordingsWith({ ...endedRecording, files: [{ kind: 'OTHER', size: 1_000_000 }] }),
  },
};

// 終わりまで再生した録画。終わりの近くから再生を始め、再生が終わると、録ってある次のエピソードを映像に重ねる (#3273)。
export const NextEpisode: Story = {
  args: {
    url: firstRecordingPath('/play/recording/:id?t=1797'),
    overrides: recordingsWith({
      ...endedRecording,
      // 映像も、差し替えた録画の長さ (30 分) で終わらせる。
      streamUrl: `${demoStreamURL}?length=1800`,
      nextRecordedEpisode: {
        __typename: 'Recording',
        id: 'Recording:next',
        name: 'こたつ探偵 #4「猫の証言」',
        startAt: endedRecording.startAt,
        thumbnailUrl: null,
        watched: true,
        service: { __typename: 'Service', id: 'Service:next', name: 'こたつテレビ' },
      },
    }),
  },
};

// 終わりまで再生した録画で、次のエピソードを録っていないとき。続きの放送を予約する操作を出す (#3273)。
export const NextBroadcast: Story = {
  args: {
    url: firstRecordingPath('/play/recording/:id?t=1797'),
    overrides: recordingsWith({
      ...endedRecording,
      streamUrl: `${demoStreamURL}?length=1800`,
      nextRecordedEpisode: null,
      nextEpisodes: [
        {
          __typename: 'Program',
          id: 'Program:next',
          name: 'こたつ探偵 #4「猫の証言」',
          startAt: endedRecording.startAt,
          ruleKeyword: 'こたつ探偵',
          service: {
            __typename: 'Service',
            id: 'Service:next',
            name: 'こたつテレビ',
            logoUrl: null,
          },
        },
      ],
    }),
  },
};
