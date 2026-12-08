import { useEffect, useRef } from 'react';
import { graphql, useMutation } from 'react-relay';

import type { useAnimeWishlistImportOnOpenMutation } from './__generated__/useAnimeWishlistImportOnOpenMutation.graphql';

// useAnimeWishlistImportOnOpen は、画面を開いたら、記録先と連携していれば (connected)、見たいリストの取り込み直しを 1 度だけ頼む (#2298)。
// サーバーは、前に問い合わせてから 1 分たっていなければ取り込まない (設計書 3.8)。取り込み終えたら、データの変更
// (ANIME_WISHLIST) で通知されるので、画面は useDataChanges で読み直す。頼めなくても、画面の操作は妨げない。
export function useAnimeWishlistImportOnOpen(connected: boolean): void {
  const [requestImport] = useMutation<useAnimeWishlistImportOnOpenMutation>(graphql`
    mutation useAnimeWishlistImportOnOpenMutation {
      refreshAnimeWishlist(force: false)
    }
  `);
  const requested = useRef(false);
  useEffect(() => {
    if (connected && !requested.current) {
      requested.current = true;
      requestImport({ variables: {}, onError: () => {} });
    }
  }, [connected, requestImport]);
}
