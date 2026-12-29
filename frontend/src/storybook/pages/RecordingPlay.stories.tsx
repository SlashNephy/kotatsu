import type { Meta, StoryObj } from '@storybook/react-vite';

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
