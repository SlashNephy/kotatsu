import type { Meta, StoryObj } from '@storybook/react-vite';
import { Box } from '@mantine/core';
import { expect, userEvent, waitFor, within } from 'storybook/test';

import type { DemoRoot } from '../../demo';
import { demoStreamURL } from '../../demo/streamURL';
import { EventRelayAlert } from '../../yunomi/EventRelayNotice';
import type { EventRelay, RelayNotice } from '../../yunomi/useEventRelay';
import { WatchLayout } from '../../yunomi/WatchLayout';
import { call, liveStreamScrambled, merge, nodeWith, withStorage } from '../conditions';
import { PageStory } from '../PageStory';

// ライブ視聴 (/play/live/$serviceId) の画面 (#2056)。静的なデモと同じ Service Worker で、デモの映像を繰り返して流す。
// 視聴が止まったとき (つなぎ直し、録画にチューナーを取られた、スクランブル)、イベントリレーの通知、番組がないとき、
// タイムシフト、再生の経路を並べる。プレイヤーがほかの視聴の画面と違う (LivePlayer) ので、再生の経路もここに置く。
const service = 'Service:1024';

const meta = {
  title: '再生/ライブ',
  component: PageStory,
  args: { url: `/play/live/${service}` },
  parameters: { layout: 'fullscreen' },
  // 音を出さない。
  beforeEach: () =>
    withStorage({ 'kotatsu.player.volume': JSON.stringify({ volume: 0, muted: true }) }),
} satisfies Meta<typeof PageStory>;

export default meta;

type Story = StoryObj<typeof meta>;

export const Default: Story = {};

// 映像が届かず、視聴が止まって、つなぎ直すまで数えているとき。
export const Disconnected: Story = {
  args: { overrides: nodeWith(service, { streamUrl: '/demo/missing.m2ts' }) },
};

// 録画にチューナーを取られて、視聴が止まったとき。止まった頃に始まった録画を、理由として出す。
export const DisconnectedByRecording: Story = {
  args: {
    overrides: merge(nodeWith(service, { streamUrl: '/demo/missing.m2ts' }), (root: DemoRoot) => ({
      recordings: (args: { filter?: { states?: string[] } | null }) => {
        if (args.filter?.states?.includes('RECORDING') !== true) {
          return call<object>(root, 'recordings', args);
        }
        const node = {
          id: 'Recording:recording-now',
          name: 'ねこの町を歩く',
          recordedFrom: new Date().toISOString(),
          service: { id: 'Service:1024', name: 'こたつテレビ', logoUrl: null },
        };

        return {
          edges: [{ node, cursor: '0' }],
          pageInfo: {
            hasNextPage: false,
            endCursor: '0',
            hasPreviousPage: false,
            startCursor: '0',
          },
        };
      },
    })),
  },
};

// スクランブルされたまま届くと決まり、つなぎ直すのをやめたとき (B-CAS カードが読めていないかもしれない)。
export const Scrambled: Story = { args: { overrides: liveStreamScrambled(service) } };

// relayNotices は、イベントリレーの追従で出す通知。起きる順に並べる。
const relayNotices: RelayNotice[] = [
  {
    kind: 'waiting',
    programId: 'Program:1',
    target: { service: { id: 'Service:1025', name: 'こたつテレビ2' }, program: null },
  },
  { kind: 'switching', from: { programId: 'Program:1', id: 'Service:1024', name: 'こたつテレビ' } },
  { kind: 'followed', from: { programId: 'Program:1', id: 'Service:1024', name: 'こたつテレビ' } },
  { kind: 'unavailable', to: { id: 'Service:1025', name: 'こたつテレビ2' } },
];

// イベントリレーの通知 (映像の下に出す部品だけを、すべて並べる)。番組が終わる時刻を待たないと起きないので、画面では開かない。
export const EventRelayNotices: Story = {
  render: () => (
    <Box p="md">
      <WatchLayout
        player={null}
        info={relayNotices.map((notice) => {
          const relay: EventRelay = {
            notice,
            switchTo: () => {},
            goBack: () => {},
            dismiss: () => {},
            awaits: () => false,
            started: () => {},
            failed: () => {},
          };

          return <EventRelayAlert key={notice.kind} relay={relay} notice={notice} />;
        })}
        panel={null}
        side={null}
      />
    </Box>
  ),
};

// 今の時刻の番組が番組表にないとき。
export const NoProgram: Story = {
  args: {
    overrides: (root: DemoRoot) => ({
      guide: (args: object) =>
        call<object[]>(root, 'guide', args).map((row) => ({ ...row, programs: [] })),
    }),
  },
};

// openMoreActions は、番組名の横の「視聴のほかの操作」のメニューを開く。番組の詳細、外部プレイヤー、タイムシフトの項目の出し分けを見る。
const openMoreActions: Story['play'] = async ({ canvas }) => {
  await userEvent.click(await canvas.findByRole('button', { name: '視聴のほかの操作' }));
  await within(document.body).findByRole('menu');
};

// 視聴のほかの操作のメニュー (番組の詳細と外部プレイヤーの項目)。
export const MoreActions: Story = { play: openMoreActions };

// 番組がないときのメニュー (番組の詳細の項目を出さない)。
export const MoreActionsWithoutProgram: Story = {
  args: { overrides: NoProgram.args?.overrides },
  play: openMoreActions,
};

// 管理者が、外部プレイヤー用の URL を無効にしているとき。
export const ExternalPlayerUrlsDisabled: Story = {
  args: {
    overrides: (root: DemoRoot) => ({
      systemSettings: () => ({
        ...call<object>(root, 'systemSettings'),
        externalPlayerUrlsEnabled: false,
      }),
    }),
  },
  play: openMoreActions,
};

// タイムシフトのバッファがあり、さかのぼって見られるとき。
const timeshift = nodeWith(service, {
  timeshiftPrograms: [{ startAt: new Date(Date.now() - 30 * 60_000).toISOString() }],
  timeshiftBuffer: {
    from: new Date(Date.now() - 30 * 60_000).toISOString(),
    gaps: [],
    streamUrl: demoStreamURL,
    hlsUrl: '/demo/timeshift/playlist.m3u8',
  },
});

export const Timeshift: Story = { args: { overrides: timeshift } };

// タイムシフトの番組の一覧を開く項目を出したメニュー。
export const TimeshiftMoreActions: Story = {
  args: { overrides: timeshift },
  play: openMoreActions,
};

// clickControl は、操作バーのボタンを押す。操作バーは、しばらく操作がないと隠れて押せなくなるので、
// 視聴者と同じく、映像の上でマウスを動かして出してから押す。
async function clickControl(canvasElement: HTMLElement, button: HTMLElement) {
  // 映像は、再生の経路によって video か canvas に描く。
  await userEvent.hover(canvasElement.querySelector('video, canvas')!);
  await waitFor(() => expect(getComputedStyle(button).pointerEvents).not.toBe('none'));
  await userEvent.click(button);
}

// タイムシフトで、ライブの端より後ろを見ているとき (一時停止してさかのぼった)。
export const TimeshiftBehind: Story = {
  args: { overrides: timeshift },
  play: async ({ canvas, canvasElement }) => {
    // 一時停止のボタンは、映像を読み込んでから出るので、長めに待つ。
    await clickControl(
      canvasElement,
      await canvas.findByRole('button', { name: '一時停止' }, { timeout: 20_000 }),
    );
  },
};

// データ放送を出しているとき。右の枠にリモコンを開く。データ放送のボタンは、映像が tenban の配信の URL のときだけ出るので、その形の URL に替える。
// URL の番号は、デモの映像の番組の番号 (1) に合わせる。違うと、プレイヤーが映像を選べない。
// Storybook には tenban がないので、映像は Service Worker がデモの映像を返す。データ放送は届かず、リモコンのボタンは押せないままになる。
export const DataBroadcast: Story = {
  args: { overrides: nodeWith(service, { streamUrl: '/internal/streams/services/1' }) },
  play: async ({ canvas, canvasElement }) => {
    await clickControl(canvasElement, await canvas.findByRole('button', { name: 'データ放送' }));
    await userEvent.click(await canvas.findByRole('radio', { name: 'リモコン' }));
    await canvas.findByRole('group', { name: 'リモコン' });
  },
};

// 再生の経路ごとの表示。kyusu がいるときは、変換した HLS を流す (Storybook には kyusu がないので、映像は届かない)。
export const KyusuRoute: Story = {
  args: {
    overrides: {
      transcoding: () => ({
        available: true,
        presets: [
          { name: '720p', codec: 'H264', passthrough: false, videoBitrate: 3_000_000 },
          { name: '1080p', codec: 'H264', passthrough: false, videoBitrate: 6_000_000 },
        ],
      }),
    },
  },
  beforeEach: () =>
    withStorage({
      'kotatsu.player.volume': JSON.stringify({ volume: 0, muted: true }),
      'kotatsu.player.quality': '720p',
    }),
};

// スーパーハイビジョン (8K) のサービスは、再生できない。
export const UnavailableSHV: Story = {
  args: { overrides: nodeWith(service, { videoFormat: 'SHV' }) },
};

// BS4K のサービスで、端末が HEVC を再生できず、kyusu もいないとき。
export const UnavailableUHDNoTranscoder: Story = {
  args: { overrides: nodeWith(service, { videoFormat: 'UHD' }) },
};
