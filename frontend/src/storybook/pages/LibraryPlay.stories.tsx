import { Anchor, Paper, Stack } from '@mantine/core';
import type { Meta, StoryObj } from '@storybook/react-vite';
import { screen, userEvent } from 'storybook/test';

import { demoStreamURL } from '../../demo/streamURL';
import { AutoCaptionsHeader, type AutoCaptionsValue } from '../../recordings/AutoCaptions';
import { asViewer, merge, minutesAgo, withStorage } from '../conditions';
import { withFakeStorage, withSaveError, withSaving } from '../offlineStorage';
import { failing, failingWith, PageStory } from '../PageStory';

// ライブラリのファイルの再生 (/play/library) の画面のうち、ライブラリだけの表示 (#2056)。静的なデモと同じ Service Worker で、デモの映像を流す。
// 番組の分かるファイルと分からないファイル、インデックスを作っている途中と書いている途中、字幕の自動生成、端末への保存、
// ファイルがない・読めない・ほかで使っているときを並べる。ほかの画面と同じ表示は「再生」の直下に置く。
const path = 'バラエティ/こたつの時間.m2ts';

const meta = {
  title: '再生/ライブラリ',
  component: PageStory,
  args: { url: `/play/library?library=archive&path=${encodeURIComponent(path)}` },
  parameters: { layout: 'fullscreen' },
  // 音を出さない。
  beforeEach: () =>
    withStorage({ 'kotatsu.player.volume': JSON.stringify({ volume: 0, muted: true }) }),
} satisfies Meta<typeof PageStory>;

export default meta;

type Story = StoryObj<typeof meta>;

const recordedFrom = minutesAgo(120);
const recordedUntil = minutesAgo(90);

// broadcast は、TS から分かった放送 (サービスと番組)。
const broadcast = {
  serviceName: 'こたつテレビ',
  jikkyoChannelId: null,
  recordedFrom,
  recordedUntil,
  service: { id: 'Service:1024', name: 'こたつテレビ', logoUrl: null },
  program: {
    name: '[字]こたつの時間',
    description: 'こたつで過ごす冬の夜を、家族の会話とともに描きます。',
    extended: [],
    startAt: recordedFrom,
    endAt: recordedUntil,
  },
};

// file は、ライブラリにある 30 分の TS。patch で差し替える。
const file = (patch: Record<string, unknown> = {}) => ({
  libraryFile: () => ({
    id: 'LibraryFile:archive/こたつの時間',
    fileId: 'archive-1',
    name: 'こたつの時間.m2ts',
    size: 2_400_000_000,
    modifiedAt: recordedUntil,
    videoFormat: 'HD',
    watchPositionMs: null,
    streamUrl: demoStreamURL,
    hlsUrl: '/demo/library/playlist.m3u8',
    library: { name: 'アーカイブ', kind: 'FOLDER' },
    // 実況のチャンネルのない局なので、過去ログは読まない。
    jikkyoCommentsUrl: '/demo/library/jikkyo.json',
    thumbnailUrl: null,
    previewUrl: null,
    cmSections: [],
    autoCaptions: [],
    autoCaptionsStatus: {
      state: 'NOT_GENERATED',
      generatedAt: null,
      model: null,
      count: 0,
      progress: null,
    },
    broadcast,
    audios: [],
    quality: { drops: 0, errors: 0, scrambled: 0 },
    index: { complete: true, writing: false, seekableSeconds: 1800, durationSeconds: 1800 },
    ...patch,
  }),
});

const captionsStatus = (patch: Partial<AutoCaptionsValue>): AutoCaptionsValue => ({
  state: 'NOT_GENERATED',
  generatedAt: null,
  model: null,
  count: 0,
  progress: null,
  ...patch,
});

export const Default: Story = { args: { overrides: file() } };

// TS から放送が分からないファイル (番組の名前の代わりにファイル名を出し、字幕の自動生成を出さない)。
export const WithoutBroadcast: Story = { args: { overrides: file({ broadcast: null }) } };

// Google Drive のファイル (パスでなくファイル名を出す)。
export const GoogleDrive: Story = {
  args: { overrides: file({ library: { name: 'マイドライブ', kind: 'GOOGLE_DRIVE' } }) },
};

// シークのインデックスを作っている途中 (シークできる所までのマークと、作っている通知)。
export const Indexing: Story = {
  args: {
    overrides: file({
      index: { complete: false, writing: false, seekableSeconds: 600, durationSeconds: null },
    }),
  },
};

// ほかのプログラムが書いている途中のファイル。
export const Writing: Story = {
  args: {
    overrides: file({
      index: { complete: false, writing: true, seekableSeconds: 600, durationSeconds: null },
    }),
  },
};

// 字幕の履歴の先頭に出す、自動生成の字幕の状態 (部品だけを、枠と同じ幅ですべて並べる)。
export const CaptionsStates: Story = {
  render: () => (
    <Stack p="md" w={400}>
      {[
        captionsStatus({}),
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
            status={status}
            settingsLink={<Anchor size="sm">録画の既定値の画面でモデルを置く</Anchor>}
            onGenerate={() => {}}
          />
        </Paper>
      ))}
    </Stack>
  ),
};

// 字幕を生成し終えたとき。放送の字幕と切り替えるボタンを出す。10 分の位置から再生し、「自動生成」を選ぶと、それまでの長い一覧を出す。
export const CaptionsGenerated: Story = {
  args: {
    overrides: file({
      autoCaptions: Array.from({ length: 120 }, (_, index) => ({
        startSeconds: index * 10,
        endSeconds: index * 10 + 6,
        text:
          index % 2 === 0
            ? 'こたつ山のふもとから、けさの様子をお伝えします'
            : '空気は冷たく、畑には霜が降りています',
      })),
      watchPositionMs: 10 * 60_000,
      autoCaptionsStatus: captionsStatus({
        state: 'GENERATED',
        count: 120,
        generatedAt: minutesAgo(30),
        model: 'whisper-small',
      }),
    }),
  },
};

// 視聴だけのユーザーには、字幕を生成するボタンを出さない。
export const AsViewer: Story = {
  args: {
    overrides: merge(
      () => file({ autoCaptionsStatus: captionsStatus({ state: 'NOT_CONFIGURED' }) }),
      asViewer('VIEWER'),
    ),
  },
};

// 字幕の生成を頼めなかったとき。
export const GenerateCaptionsFailed: Story = {
  args: { overrides: { ...file(), generateLibraryCaptions: failing() } },
  play: async ({ canvas }) => {
    await userEvent.click(await canvas.findByRole('button', { name: '自動字幕を生成する' }));
  },
};

// offlineId は、file() のファイルを端末に保存するときの ID。
const offlineId = 'library-archive-1';

// 端末に保存したとき。カードに保存した大きさを、メニューにオフライン再生と端末から削除を出す。
export const SavedOffline: Story = {
  args: { overrides: file() },
  beforeEach: () =>
    withFakeStorage([
      {
        id: offlineId,
        name: '[字]こたつの時間',
        serviceName: 'こたつテレビ',
        startAt: recordedFrom,
        size: 2_400_000_000,
      },
    ]),
  play: async ({ canvas }) => {
    await userEvent.click(await canvas.findByRole('button', { name: 'そのほかの操作' }));
    await screen.findByRole('menuitem', { name: 'オフライン再生' });
  },
};

// 端末に保存している途中。進み具合と中止のボタンを出す。
export const SavingOffline: Story = {
  args: { overrides: file() },
  beforeEach: () => withSaving(offlineId),
};

// 端末に保存できなかったとき (空きが足りない、ほかのタブが保存している、そのほか)。
export const SaveOfflineQuota: Story = {
  args: { overrides: file() },
  beforeEach: () => withSaveError(offlineId, 'quota'),
};

export const SaveOfflineBusy: Story = {
  args: { overrides: file() },
  beforeEach: () => withSaveError(offlineId, 'busy'),
};

export const SaveOfflineFailed: Story = {
  args: { overrides: file() },
  beforeEach: () => withSaveError(offlineId, 'failed'),
};

// ファイルがないとき、対応していないファイル、ほかで使っているとき。
export const FileNotFound: Story = {
  args: { overrides: { libraryFile: failingWith({ code: 'NOT_FOUND' }) } },
};

export const Unsupported: Story = {
  args: { overrides: { libraryFile: failingWith({ code: 'BAD_USER_INPUT' }) } },
};

export const Busy: Story = {
  args: { overrides: { libraryFile: failingWith({ code: 'CONFLICT' }) } },
};
