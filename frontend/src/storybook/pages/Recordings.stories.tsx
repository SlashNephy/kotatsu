import type { Meta, StoryObj } from '@storybook/react-vite';
import { expect, userEvent, within } from 'storybook/test';

import type { DemoRoot } from '../../demo';
import { paginate } from '../../demo/data';
import { asViewer, call, recordingsWith } from '../conditions';
import {
  cycle,
  longProgramNames,
  longProgramNamesWithoutMarks,
  longServiceNames,
  longTagNames,
} from '../longText';
import { failing, holdAll, PageStory } from '../PageStory';

// 録画の一覧 (/recordings) の画面 (#2056)。録画のカードの状態のマーク、ルールで絞った一覧、まとめて消す操作などを並べる。
const meta = {
  title: 'ページ/録画',
  component: PageStory,
  args: { url: '/recordings' },
  parameters: { layout: 'fullscreen' },
} satisfies Meta<typeof PageStory>;

export default meta;

type Story = StoryObj<typeof meta>;

const emptyRecordings = (args: { first: number; after?: string | null }) =>
  paginate([], args.first, args.after);

export const Default: Story = {};

export const Loading: Story = { args: { hold: holdAll } };

// 録画がまだ 1 つもないとき。
export const Empty: Story = { args: { overrides: { recordings: emptyRecordings } } };

export const Error: Story = { args: { overrides: { recordings: failing() } } };

// カードのマークの出し分け。新しい順に、録画中、ドロップあり、途切れあり、失敗、スクランブル、CM の見分けの注記、サムネイルなし、
// 見かけ (続きから見る位置あり) の録画を並べる。
// card は、カードのマークを 1 つだけ見せるよう、デモの録画が持つマーク (ドロップ、保護、続きの位置) を外してから patch を当てる。
const card = (patch: Record<string, unknown>) => ({
  protected: false,
  drops: 0,
  errors: 0,
  watchPositionMs: null,
  watched: false,
  ...patch,
});

// partial は、放送の途中の 15 分から、終わる 10 分前までだけ録れた録画にする。
const partial = (recording: Record<string, unknown>) => ({
  ...card({ state: 'PARTIAL' }),
  recordedFrom: new Date(Date.parse(String(recording['startAt'])) + 15 * 60_000).toISOString(),
  recordedUntil: new Date(Date.parse(String(recording['endAt'])) - 10 * 60_000).toISOString(),
});

export const CardStates: Story = {
  args: {
    overrides: recordingsWith(
      card({ state: 'RECORDING', recordedUntil: null }),
      card({ state: 'COMPLETED_WITH_ERRORS', drops: 128, errors: 12 }),
      partial,
      card({ state: 'STOPPED' }),
      card({
        state: 'FAILED',
        recordedUntil: null,
        failureReason: 'TUNER_UNAVAILABLE',
        thumbnailUrl: null,
        previewUrl: null,
      }),
      card({
        state: 'COMPLETED_WITH_ERRORS',
        scrambled: 900_000,
        scrambleWarning: true,
        scrambledRatio: 0.9,
      }),
      card({ state: 'COMPLETED', cmDetectionNote: '映像のない区間がありました' }),
      card({ state: 'COMPLETED', thumbnailUrl: null, previewUrl: null, watchFrame: null }),
      card({ state: 'COMPLETED', watchPositionMs: 20 * 60_000 }),
      card({ state: 'COMPLETED', watchPositionMs: 29 * 60_000, watched: true }),
    ),
  },
};

// ルールで絞った一覧 (ルールの画面から開いたとき)。
export const ByRule: Story = { args: { url: '/recordings?rule=Rule:1' } };

// ルールで絞って、一致する録画がないとき。
export const ByRuleNoMatch: Story = {
  args: { url: '/recordings?rule=Rule:1', overrides: { recordings: emptyRecordings } },
};

// captionMatch は、録画を始めてから seconds 秒後に出た字幕。
const captionMatch = (recordedFrom: unknown, source: string, seconds: number, text: string) => ({
  source,
  from: new Date(Date.parse(String(recordedFrom)) + seconds * 1000).toISOString(),
  text,
});

// 字幕の文で探したとき。1 枚目は放送の字幕と自動生成の字幕の両方、2 枚目は放送の字幕だけ、3 枚目は自動生成の字幕だけに一致する。
export const CaptionMatches: Story = {
  args: {
    url: `/recordings?captionKeywords=${encodeURIComponent(JSON.stringify([{ text: '天気' }]))}`,
    overrides: (root: DemoRoot) => ({
      recordings: (args: { first: number }) => {
        const page = call<{ pageInfo: object; edges: { node: Record<string, unknown> }[] }>(
          root,
          'recordings',
          { first: args.first },
        );
        const matches = [
          [
            ['ARIB', 62, 'では、天気をお伝えします。'],
            ['AUTO', 63, 'では天気をお伝えします'],
            ['ARIB', 340, '週末の天気は、下り坂に\n向かう見込みです。'],
            ['AUTO', 341, '週末の天気は下り坂に向かう見込みです'],
          ],
          [['ARIB', 1205, 'あすの天気です。']],
          [
            [
              'AUTO',
              3725,
              '天気が良ければ山の上から海まで見渡せるということで朝早くから大勢の人が集まっていました',
            ],
          ],
        ] as const;

        return {
          ...page,
          pageInfo: { ...page.pageInfo, hasNextPage: false },
          edges: page.edges.slice(0, matches.length).map((edge, i) => ({
            ...edge,
            captionMatches: (matches[i] ?? []).map(([source, seconds, text]) =>
              captionMatch(edge.node['recordedFrom'], source, seconds, text),
            ),
          })),
        };
      },
    }),
  },
};

// 続きがあり、「さらに読み込む」を出すとき。
export const HasMore: Story = {
  args: {
    overrides: (root: DemoRoot) => ({
      recordings: (args: { first: number }) => ({
        ...call<object>(root, 'recordings', { ...args, first: 3 }),
        pageInfo: { hasNextPage: true, endCursor: '2', hasPreviousPage: false, startCursor: '0' },
      }),
    }),
  },
};

// 視聴者ロールのユーザー (録画を消せない) から見たとき。まとめて消すボタンを出さない。
export const AsViewer: Story = { args: { overrides: asViewer('VIEWER') } };

// まとめて消す録画を選んでいるとき。
export const Selecting: Story = {
  play: async ({ canvas }) => {
    await userEvent.click(await canvas.findByRole('button', { name: '選択' }));
    // 録画中の録画は消せないので、選べる録画のうち最初のものを選ぶ。
    const selectable = (await canvas.findAllByRole('checkbox')).find(
      (checkbox) => checkbox.getAttribute('aria-disabled') !== 'true',
    );
    if (selectable !== undefined) {
      await userEvent.click(selectable);
    }
  },
};

// まとめて消した後の通知。
export const Deleted: Story = {
  play: async ({ canvas }) => {
    await userEvent.click(await canvas.findByRole('button', { name: '選択' }));
    // 録画中の録画は消せないので、選べる録画のうち最初のものを選ぶ。
    const selectable = (await canvas.findAllByRole('checkbox')).find(
      (checkbox) => checkbox.getAttribute('aria-disabled') !== 'true',
    );
    if (selectable !== undefined) {
      await userEvent.click(selectable);
    }
    await userEvent.click(await canvas.findByRole('button', { name: '選択した1件を削除' }));
    // 確認のダイアログは、Story の外 (ポータル) に出る。
    const dialog = await within(document.body).findByRole('dialog');
    await userEvent.click(await within(dialog).findByRole('button', { name: '選択した1件を削除' }));
    await expect(await canvas.findByRole('status')).toBeVisible();
  },
};

// withLongService は、録画の局を、名前の長い別の局にする。ID も変え、同じ局のほかの録画の名前で上書きされないようにする。
const withLongService = (
  recording: Record<string, unknown>,
  index: number,
  patch: Record<string, unknown> = {},
) => ({
  service: {
    ...(recording['service'] as object),
    id: `Service:long-${index}`,
    name: cycle(longServiceNames, index),
    ...patch,
  },
});

// 番組名、局名、タグが長く、カードのマークがすべて付くとき。CI で、はみ出しと重なりを検査する (#2967、e2e/storybook/layout.spec.ts)。
export const LongText: Story = {
  args: {
    overrides: recordingsWith(
      ...Array.from({ length: 6 }, (_, index) => (recording: Record<string, unknown>) => ({
        name: cycle(longProgramNames, index),
        ...withLongService(recording, index),
        tags: longTagNames.map((name) => ({ id: `Tag:${name}`, name })),
        state: 'PARTIAL',
        drops: 128,
        errors: 12,
        scrambled: 900_000,
        scrambleWarning: true,
        scrambledRatio: 0.9,
        replacedProgramName: cycle(longProgramNames, index + 1),
        cmDetectionNote: '映像のない区間がありました',
        cmVideoMissingSeconds: 30,
        watchPositionMs: 20 * 60_000,
        watched: true,
      })),
    ),
  },
};

// 番組名と局名が長く、サムネイル、ロゴ、タグ、マークがないとき。LongText と同じく CI で検査する。
export const LongTextWithoutOptions: Story = {
  args: {
    overrides: recordingsWith(
      ...Array.from({ length: 6 }, (_, index) => (recording: Record<string, unknown>) => ({
        ...card({ state: 'COMPLETED' }),
        name: cycle(longProgramNamesWithoutMarks, index),
        ...withLongService(recording, index, { logoUrl: null }),
        tags: [],
        thumbnailUrl: null,
        previewUrl: null,
        watchFrame: null,
      })),
    ),
  },
};
