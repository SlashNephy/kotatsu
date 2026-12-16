import type { Meta, StoryObj } from '@storybook/react-vite';

import { libraryHit, withLibraryFiles } from '../../test/siteSearch';
import { holdAll, PageStory } from '../PageStory';

// ヘッダーの検索の結果 (/find) の画面。デモにはライブラリがないので、ライブラリの欄は応答を差し替えて出す (#2802)。
const meta = {
  title: 'ページ/検索の結果',
  component: PageStory,
  args: { url: '/find?q=こたつ' },
  parameters: { layout: 'fullscreen' },
} satisfies Meta<typeof PageStory>;

export default meta;

type Story = StoryObj<typeof meta>;

export const Default: Story = {};

export const Loading: Story = { args: { hold: holdAll } };

// ライブラリのファイルも見つかったとき。録画の下に出す。
export const LibraryFiles: Story = {
  args: {
    overrides: withLibraryFiles({
      hits: [
        libraryHit('archive', 'ドラマ/2025/こたつ探偵 第1話.ts'),
        libraryHit('archive', 'ドラマ/2025/こたつ探偵 第2話.ts'),
        libraryHit('drive', 'こたつ特集.m2ts'),
      ],
      hasMore: true,
    }),
  },
};

// ライブラリを探している間。ほかの種類の結果は先に出す。
export const SearchingLibraries: Story = {
  args: {
    overrides: withLibraryFiles({ hits: [] }),
    hold: (operation) => operation.name === 'SiteSearchLibraryFilesQuery',
  },
};

// 最後まで探せなかったライブラリがあるとき。
export const IncompleteLibraries: Story = {
  args: {
    overrides: withLibraryFiles({
      hits: [libraryHit('archive', 'ドラマ/2025/こたつ探偵 第1話.ts')],
      incompleteLibraries: ['drive'],
    }),
  },
};

// ライブラリを探せなかったとき。
export const LibrariesFailed: Story = {
  args: { overrides: withLibraryFiles(new Error('the demo server failed')) },
};

export const Empty: Story = { args: { url: '/find?q=該当なし' } };
