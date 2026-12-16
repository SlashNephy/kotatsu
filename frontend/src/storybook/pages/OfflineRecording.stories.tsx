import type { Meta, StoryObj } from '@storybook/react-vite';

import { demoStreamURL } from '../../demo/streamURL';
import { all, withStorage } from '../conditions';
import { withFakeStorage } from '../offlineStorage';
import { PageStory } from '../PageStory';

// 端末に保存した録画の再生 (/play/offline/$recordingId) の画面のうち、オフラインだけの表示 (#2056)。端末の保存先をメモリの上の偽物に
// 差し替え、デモの映像を保存した録画として流す。ほかの画面と同じ表示は「再生」の直下に置く。
const id = 'Recording:offline-1';

const meta = {
  title: '再生/オフライン',
  component: PageStory,
  args: { url: `/play/offline/${id}` },
  parameters: { layout: 'fullscreen' },
} satisfies Meta<typeof PageStory>;

export default meta;

type Story = StoryObj<typeof meta>;

// 保存した録画を再生するとき。保存した情報に説明がないので、説明のカードは出さない。
export const Default: Story = {
  beforeEach: async () => {
    const video = await (await fetch(demoStreamURL)).blob();
    const restoreStorage = await withFakeStorage([
      {
        id,
        name: '[字]ドキュメンタリー「森の一年」',
        serviceName: 'デモ総合',
        startAt: '2026-11-20T21:00:00+09:00',
        recordedUntil: '2026-11-20T21:01:04+09:00',
        size: video.size,
        video,
      },
    ]);

    // 音を出さない。
    return all(
      restoreStorage,
      withStorage({ 'kotatsu.player.volume': JSON.stringify({ volume: 0, muted: true }) }),
    );
  },
};

// 保存していない録画を開いたとき。
export const NotFound: Story = { beforeEach: () => withFakeStorage([]) };
