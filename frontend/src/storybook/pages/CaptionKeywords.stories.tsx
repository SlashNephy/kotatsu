import type { Meta, StoryObj } from '@storybook/react-vite';
import { userEvent } from 'storybook/test';

import { paginate } from '../../demo/data';
import { minutesAgo } from '../conditions';
import { chooseInMenu } from '../menu';
import { failing, holdAll, PageStory } from '../PageStory';

// 字幕キーワード (/caption-keywords) の画面 (#3277)。登録した語が字幕に出た場面の一覧と、語の登録、編集、削除を並べる。
const meta = {
  title: 'ページ/字幕キーワード',
  component: PageStory,
  args: { url: '/caption-keywords' },
  parameters: { layout: 'fullscreen' },
} satisfies Meta<typeof PageStory>;

export default meta;

type Story = StoryObj<typeof meta>;

const service = (id: number, name: string) => ({
  id: `Service:${id}`,
  name,
  logoUrl: null,
  serviceId: id,
  gone: false,
  channelType: { displayName: '地上波' },
});
const kotatsu = service(1024, 'こたつ放送');
const mikan = service(1032, 'みかんテレビ');

const orange = {
  id: 'CaptionKeyword:1',
  text: 'みかん',
  regexp: false,
  caseSensitive: false,
  services: [],
};
const cat = {
  id: 'CaptionKeyword:2',
  text: '三毛猫|こたつ猫',
  regexp: true,
  caseSensitive: false,
  services: [kotatsu, mikan],
};
const keywords = [orange, cat];

// at は、minutes 分前から seconds 秒後の時刻。
const at = (minutes: number, seconds: number) =>
  new Date(Date.parse(minutesAgo(minutes)) + seconds * 1000).toISOString();

const scenes = () => {
  const news = {
    recording: null,
    timeshiftProgram: {
      name: '昼の情報ワイド[字]',
      startAt: minutesAgo(60),
      endAt: null,
      promoting: false,
      service: kotatsu,
    },
    source: 'ARIB',
    expiresAt: at(-300, 0),
  };
  const recorded = {
    recording: {
      id: 'Recording:1',
      name: 'どうぶつ散歩[字][再]',
      startAt: minutesAgo(1500),
      endAt: minutesAgo(1470),
      recordedFrom: minutesAgo(1500),
      gaps: [],
      service: mikan,
    },
    timeshiftProgram: null,
    expiresAt: null,
  };

  return [
    {
      ...news,
      id: 'scene-5',
      keyword: orange,
      from: at(60, 340),
      text: '今年のみかんは甘いそうですね',
      textBefore: '産地からは 明るい声も聞かれました',
      textAfter: 'はい 夏の日照りが\nよかったということです',
    },
    {
      ...news,
      id: 'scene-4',
      keyword: orange,
      from: at(60, 312),
      text: '続いては 冬の味覚\nみかんの話題です',
      textBefore: '気をつけてお出かけください',
      textAfter: '産地では 収穫が最盛期です',
    },
    {
      ...recorded,
      id: 'scene-3',
      source: 'ARIB',
      keyword: cat,
      from: at(1500, 905),
      text: 'この家の三毛猫は 十五歳',
      textBefore: '坂の上に 古い家がありました',
      textAfter: '日なたがお気に入りです',
    },
    {
      ...recorded,
      id: 'scene-2',
      source: 'AUTO',
      keyword: orange,
      from: at(1500, 611),
      text: 'みかんの箱に入ってしまいました',
      textBefore: '',
      textAfter: '',
    },
  ];
};

const withScenes =
  (items: () => ReturnType<typeof scenes>, registered: typeof keywords = keywords) =>
  () => ({
    captionKeywords: () => registered,
    captionScenes: ({ first, after }: { first: number; after?: string | null }) =>
      paginate(items(), first, after),
  });

// 場面があるとき。タイムシフトの場面、録画の場面、自動生成した字幕の場面。
export const Default: Story = { args: { overrides: withScenes(scenes) } };

export const Loading: Story = { args: { hold: holdAll } };

// まだ 1 つも登録していないとき。
export const Empty: Story = {};

// 登録したが、場面がまだないとき。
export const NoScenes: Story = { args: { overrides: withScenes(() => []) } };

// 場面を読めなかったとき。
export const Failed: Story = {
  args: { overrides: () => ({ captionKeywords: () => keywords, captionScenes: failing() }) },
};

// 続きがあるとき。
export const More: Story = {
  args: {
    overrides: withScenes(() =>
      Array.from({ length: 20 }, (_, index) =>
        scenes().map((scene) => ({ ...scene, id: `${scene.id}-${index}` })),
      ).flat(),
    ),
  },
};

// 語の一覧。
export const Keywords: Story = {
  args: { url: '/caption-keywords?manage=true', overrides: withScenes(scenes) },
};

// 上限まで登録したとき。
export const Full: Story = {
  args: {
    url: '/caption-keywords?manage=true',
    overrides: withScenes(
      scenes,
      Array.from({ length: 50 }, (_, index) => ({
        ...orange,
        id: `CaptionKeyword:${index}`,
        text: `みかん${index + 1}`,
      })),
    ),
  },
};

// 新しく登録するダイアログ。
export const Create: Story = {
  play: async ({ canvas }) => {
    await userEvent.click(await canvas.findByRole('button', { name: 'キーワードを登録' }));
  },
};

// 語を変えたとき (前の場面が消えることを示す)。
export const Edit: Story = {
  args: { url: '/caption-keywords?manage=true', overrides: withScenes(scenes) },
  play: async ({ canvas }) => {
    await chooseInMenu(canvas, 'みかんの操作', '編集');
    const input = document.body.querySelector<HTMLInputElement>('[role="dialog"] input[required]');
    await userEvent.type(input!, '箱');
  },
};

// 削除の確認。
export const Delete: Story = {
  args: { url: '/caption-keywords?manage=true', overrides: withScenes(scenes) },
  play: async ({ canvas }) => {
    await chooseInMenu(canvas, 'みかんの操作', '削除');
  },
};
