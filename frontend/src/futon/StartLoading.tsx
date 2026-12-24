import { Suspense, type ReactNode } from 'react';

import { ErrorBoundary } from './ErrorBoundary';

// StartLoading は、子の読み込みを、隣に並べた部品の読み込みと同時に始める。子は、読み込むだけで何も描かない部品にする。
// 1 つの Suspense の中に読み込む部品を並べると、React は最初の部品が待ち始めてから 0.3 秒ほど後に次の部品を描き始めるので、
// 読み始めるのも遅れる。子を別の Suspense で包めば、同じ描画の中で始まる。
// 読めなかったことは、同じデータを描く部品が示す。
export function StartLoading({ children }: { children: ReactNode }) {
  return (
    <ErrorBoundary fallback={() => null}>
      <Suspense fallback={null}>{children}</Suspense>
    </ErrorBoundary>
  );
}
