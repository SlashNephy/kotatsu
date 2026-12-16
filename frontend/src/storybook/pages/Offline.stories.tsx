import type { Meta, StoryObj } from '@storybook/react-vite';

import { rereadSaved, type SavedRecording, withFakeStorage, withSaving } from '../offlineStorage';
import { holdAll, PageStory } from '../PageStory';

// オフラインで見る録画 (/offline) の画面 (#2056)。端末に保存した録画の一覧、使っている量、保存の永続化を拒否されたとき、
// 保存している途中 (大きさが分かるか)、何も保存していないときの表示を並べる。既定は、Storybook を開いたブラウザに
// 保存したものを読む。ほかの Story は、端末の保存先 (navigator.storage) を、メモリの上の偽物に差し替える。
const meta = {
  title: 'ページ/オフライン',
  component: PageStory,
  args: { url: '/offline' },
  parameters: { layout: 'fullscreen' },
} satisfies Meta<typeof PageStory>;

export default meta;

type Story = StoryObj<typeof meta>;

const recordings: SavedRecording[] = [
  {
    id: 'Recording:offline-1',
    name: '[字]ドキュメンタリー「森の一年」',
    serviceName: 'デモ総合',
    startAt: '2026-11-20T21:00:00+09:00',
    size: 3_200_000_000,
  },
  {
    id: 'Recording:offline-2',
    name: '料理の時間',
    serviceName: 'デモ教育',
    startAt: '2026-11-18T18:00:00+09:00',
    size: 850_000_000,
  },
];

// 既定。Storybook を開いたブラウザに保存した録画を読む。
export const Default: Story = {
  beforeEach: rereadSaved,
};

// GraphQL を読まない画面なので、デモの応答を待たせても変わらない。
export const Loading: Story = { args: { hold: holdAll } };

// 保存した録画があるとき。新しく放送したものから並べ、使っている量と上限を出す。
export const Saved: Story = { beforeEach: () => withFakeStorage(recordings) };

// 何も保存していないとき。
export const Empty: Story = { beforeEach: () => withFakeStorage([]) };

// ブラウザが保存の永続化を拒否したとき (容量が足りなくなると消されうる)。
export const NotPersisted: Story = {
  beforeEach: () => withFakeStorage(recordings, { persisted: false }),
};

// 保存している途中で、大きさが分かるとき (読み込んだ量と、全体の割合)。
export const SavingWithTotal: Story = {
  beforeEach: () => withSaving('Recording:saving-1', { saved: recordings }),
};

// 保存を始めたばかりで、大きさがまだ分からないとき (読み込んだ量だけを出す)。
export const SavingWithoutTotal: Story = {
  beforeEach: () => withSaving('Recording:saving-2', { saved: recordings, started: false }),
};
