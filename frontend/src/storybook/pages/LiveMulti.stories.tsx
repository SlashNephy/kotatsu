import type { Meta, StoryObj } from '@storybook/react-vite';

import { demoStreamURL } from '../../demo/streamURL';
import { minutesAgo, nodeWith, withStorage } from '../conditions';
import { PageStory } from '../PageStory';

// 並べて見る画面 (/live/multi、#2925)。静的なデモと同じ Service Worker で、デモの映像を繰り返して流す。
// 1 枚目の局にはタイムシフトのバッファを持たせ、操作バーのボタンが最も多い枚 (再生のボタンが加わる) も並べる。
const first = 'Service:1024';

// urlOf は、サービスの ID の番号 ids を並べた画面のパスを返す。
const urlOf = (ids: readonly number[]) =>
  `/live/multi?services=${encodeURIComponent(ids.map((id) => `Service:${id}`).join(','))}`;

const meta = {
  title: '再生/並べて見る',
  component: PageStory,
  args: {
    url: urlOf([1024, 1032]),
    overrides: nodeWith(first, {
      timeshiftPrograms: [{ startAt: minutesAgo(30) }],
      timeshiftBuffer: {
        from: minutesAgo(30),
        gaps: [],
        streamUrl: demoStreamURL,
        hlsUrl: '/demo/timeshift/playlist.m3u8',
      },
    }),
  },
  parameters: { layout: 'fullscreen' },
  // 音を出さない。
  beforeEach: () =>
    withStorage({ 'kotatsu.player.volume': JSON.stringify({ volume: 0, muted: true }) }),
} satisfies Meta<typeof PageStory>;

export default meta;

type Story = StoryObj<typeof meta>;

export const TwoServices: Story = {};

// 3 カラムに並び、スマートフォンでは枚が最も狭くなるとき。
export const FiveServices: Story = { args: { url: urlOf([1024, 1032, 1040, 141, 181]) } };
