import type { Meta, StoryObj } from '@storybook/react-vite';

import { demoStreamURL } from '../../demo/streamURL';
import { minutesAgo, withStorage } from '../conditions';
import { failingWith, PageStory } from '../PageStory';

// タイムシフトの再生 (/play/timeshift/$serviceId) の画面のうち、タイムシフトだけの表示 (#2056)。静的なデモと同じ Service Worker で、
// デモの映像を流す。終わった番組と放送中の番組、途切れた区間、名前のない番組、番組がないときを並べる。
// ほかの画面と同じ表示は「再生」の直下に置く。
const startAt = minutesAgo(90);

const meta = {
  title: '再生/タイムシフト',
  component: PageStory,
  args: { url: `/play/timeshift/Service:1024?program=${encodeURIComponent(startAt)}` },
  parameters: { layout: 'fullscreen' },
  // 音を出さない。
  beforeEach: () =>
    withStorage({ 'kotatsu.player.volume': JSON.stringify({ volume: 0, muted: true }) }),
} satisfies Meta<typeof PageStory>;

export default meta;

type Story = StoryObj<typeof meta>;

// program は、バッファにある 30 分の番組。
const program = (patch: Record<string, unknown> = {}) => ({
  timeshiftProgram: () => ({
    name: '[字]ドキュメンタリー「森の一年」',
    startAt,
    endAt: minutesAgo(60),
    playableFrom: startAt,
    gaps: [],
    streamUrl: demoStreamURL,
    hlsUrl: '/demo/timeshift/playlist.m3u8',
    service: { id: 'Service:1024', name: 'こたつテレビ', logoUrl: null, videoFormat: 'HD' },
    ...patch,
  }),
});

export const Default: Story = { args: { overrides: program() } };

// 放送中の番組 (終わりの時刻がまだない)。
export const OnAir: Story = { args: { overrides: program({ endAt: null }) } };

// 録れていない区間 (チューナーを取られたなど) があるとき。シークバーにマークを出す。
export const WithGaps: Story = {
  args: {
    overrides: program({ gaps: [{ from: minutesAgo(80), to: minutesAgo(75) }] }),
  },
};

// 番組の先頭が録れておらず、途中から再生できるとき。
export const PlayableFromMiddle: Story = {
  args: { overrides: program({ playableFrom: minutesAgo(85) }) },
};

// 名前のない番組。
export const Untitled: Story = { args: { overrides: program({ name: '' }) } };

// バッファから消えた番組。
export const NotFound: Story = {
  args: { overrides: { timeshiftProgram: failingWith({ code: 'NOT_FOUND' }) } },
};
