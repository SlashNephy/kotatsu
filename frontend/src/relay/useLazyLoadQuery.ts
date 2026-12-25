import { useContext, useEffect, useEffectEvent, useState } from 'react';
import { useLazyLoadQuery as useRelayLazyLoadQuery, type GraphQLTaggedNode } from 'react-relay';
import type { OperationType, VariablesOf } from 'relay-runtime';

import { ErrorBoundaryAttemptContext } from '../futon';

type Options = Parameters<typeof useRelayLazyLoadQuery>[2];

// useLazyLoadQuery は、react-relay の useLazyLoadQuery に、いちばん近い ErrorBoundary が戻した回数を、読み込みのキー (fetchKey) として混ぜる。
// サーバーが戻って ErrorBoundary が子を描き直したとき、失敗を保持している Relay に、送り直させるため。
// 回数は境界ごとなので、ほかの境界の中で読み込み済みのクエリは、読み直さない。
//
// react-relay は、描いた部品の effect が片付けられてから走り直すと、読み込みのキーを変えて読み直す。開発中の StrictMode は、
// 待つ表示から戻るたびに effect を走り直させるので、network-only では、送って待つ表示に戻ることを繰り返す。
// effect を片付けたら、描いてある要求の結果を、ストアから読む (store-or-network)。本番では、片付けるのは画面を閉じるときだけなので、
// いつもサーバーから読む。
export function useLazyLoadQuery<TQuery extends OperationType>(
  query: GraphQLTaggedNode,
  variables: VariablesOf<TQuery>,
  options?: Options,
): TQuery['response'] {
  const attempt = useContext(ErrorBoundaryAttemptContext);
  // 戻していなければ、渡された options をそのまま使い、react-relay の useLazyLoadQuery と同じに振る舞う。
  const resolved =
    attempt === 0
      ? options
      : { ...options, fetchKey: `${options?.fetchKey ?? ''}:retry${attempt}` };
  const networkOnly = resolved?.fetchPolicy === 'network-only';
  const request = networkOnly ? JSON.stringify([variables, resolved.fetchKey]) : undefined;
  // loaded は、描いた後に effect を片付けた、network-only の要求。
  const [loaded, setLoaded] = useState<string>();
  const remember = useEffectEvent(() => setLoaded(request));
  useEffect(() => () => remember(), []);

  return useRelayLazyLoadQuery<TQuery>(
    query,
    variables,
    networkOnly && loaded === request ? { ...resolved, fetchPolicy: 'store-or-network' } : resolved,
  );
}
