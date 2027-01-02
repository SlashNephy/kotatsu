import type { Meta, StoryObj } from '@storybook/react-vite';
import { userEvent } from 'storybook/test';

import { GraphQLRequestError } from '../../relay/requestError';
import { minutesAgo } from '../conditions';
import { failingWith, holdAll, PageStory } from '../PageStory';

// タイムシフトの字幕検索 (/timeshift) の画面 (#3277)。探す前、当たった番組、当たらなかったとき、多すぎるとき、条件の誤り、
// タイムシフトで録っている放送局がないときの表示を並べる。
const keywords = encodeURIComponent(
  JSON.stringify([{ text: 'みかん', regexp: false, caseSensitive: false }]),
);
const meta = {
  title: 'ページ/タイムシフトの字幕検索',
  component: PageStory,
  args: { url: `/timeshift?keywords=${keywords}` },
  parameters: { layout: 'fullscreen' },
} satisfies Meta<typeof PageStory>;

export default meta;

type Story = StoryObj<typeof meta>;

const services = [
  { id: 'Service:1024', name: 'こたつ放送', logoUrl: null },
  { id: 'Service:1032', name: 'みかんテレビ', logoUrl: null },
];

// at は、minutes 分前から seconds 秒後の時刻。
const at = (minutes: number, seconds: number) =>
  new Date(Date.parse(minutesAgo(minutes)) + seconds * 1000).toISOString();

const results = () => [
  {
    program: {
      name: '昼の情報ワイド[字]',
      startAt: minutesAgo(60),
      endAt: null,
      service: services[0],
    },
    matches: [
      { from: at(60, 312), to: at(60, 315), text: '続いては 冬の味覚\nみかんの話題です' },
      { from: at(60, 340), to: at(60, 343), text: '今年のみかんは甘いそうですね' },
      { from: at(60, 401), to: at(60, 404), text: '（店主）みかんは こたつで食べるのが一番' },
      { from: at(60, 455), to: at(60, 458), text: 'みかんの皮も 捨てないでください' },
    ],
  },
  {
    program: {
      name: '朝のニュース',
      startAt: minutesAgo(240),
      endAt: minutesAgo(180),
      service: services[1],
    },
    matches: [
      { from: at(240, 1805), to: at(240, 1808), text: 'みかんの出荷が 最盛期を迎えています' },
    ],
  },
];

const withSearch = (search: () => unknown) => () => ({
  timeshiftServices: () => services,
  timeshiftCaptionSearch: search,
});

// 当たった番組があるとき。多く当たった番組は、初めの 3 件だけを出す。
export const Default: Story = {
  args: { overrides: withSearch(() => ({ truncated: false, results: results() })) },
};

// 探す前。
export const BeforeSearch: Story = {
  args: {
    url: '/timeshift',
    overrides: withSearch(() => ({ truncated: false, results: [] })),
  },
};

export const Loading: Story = { args: { hold: holdAll } };

// 当たった番組がないとき。
export const Empty: Story = {
  args: { overrides: withSearch(() => ({ truncated: false, results: [] })) },
};

// 当たった番組が上限を超えたとき。
export const Truncated: Story = {
  args: { overrides: withSearch(() => ({ truncated: true, results: results() })) },
};

// 正規表現が読めないなど、条件に誤りがあるとき。
export const BadKeywords: Story = {
  args: { overrides: withSearch(failingWith({ code: 'BAD_USER_INPUT' })) },
};

// 検索に失敗したとき。
export const Failed: Story = {
  args: {
    overrides: withSearch(() => {
      throw new GraphQLRequestError('internal error', 500, 'INTERNAL');
    }),
  },
};

// タイムシフトで録っている放送局がないとき。
export const Disabled: Story = { args: { url: '/timeshift' } };

// 4 件目からの字幕も出したとき。
export const Expanded: Story = {
  args: { overrides: withSearch(() => ({ truncated: false, results: results() })) },
  play: async ({ canvas }) => {
    await userEvent.click(await canvas.findByRole('button', { name: /ほかに/ }));
  },
};
