import { createRootValue } from '../demo/data';
import { createEventHub } from '../demo/events';

type Hit = ReturnType<typeof libraryHit>;

// libraryHit は、ヘッダーの検索で見つけた、ライブラリ library のファイル path。
export function libraryHit(library: string, path: string) {
  const segments = path.split('/');

  return {
    library: { name: library, kind: 'FOLDER' },
    entry: {
      name: segments.at(-1)!,
      path,
      directory: false,
      size: 1_800_000_000,
      modifiedAt: '2026-11-20T21:00:00+09:00',
      playable: true,
    },
    folderNames: segments.slice(0, -1),
  };
}

// withLibraryFiles は、ライブラリがあり、ヘッダーの検索でライブラリのファイルを files で返す、デモの応答の差し替えを返す。
// files がエラーなら、ライブラリの検索だけを失敗させる (#2802)。
export function withLibraryFiles(
  files: { hits: Hit[]; hasMore?: boolean; incompleteLibraries?: string[] } | Error,
  now = Date.now(),
) {
  const root = createRootValue(createEventHub(), now) as {
    siteSearch: (args: { query: string }) => object;
  };

  return {
    libraries: () => [
      { name: 'main', kind: 'POOL' },
      { name: 'archive', kind: 'FOLDER' },
    ],
    siteSearch: (args: { query: string }) => ({
      ...root.siteSearch(args),
      libraryFiles: () => {
        if (files instanceof Error) {
          throw files;
        }

        return { hasMore: false, incompleteLibraries: [], ...files };
      },
    }),
  };
}
