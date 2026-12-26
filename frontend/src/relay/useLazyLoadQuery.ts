import { useContext, useEffect, useEffectEvent, useState } from 'react';
import { useLazyLoadQuery as useRelayLazyLoadQuery, type GraphQLTaggedNode } from 'react-relay';
import { getRequest, type OperationType, type VariablesOf } from 'relay-runtime';

import { ErrorBoundaryAttemptContext } from '../futon';

type Options = Parameters<typeof useRelayLazyLoadQuery>[2];

// useLazyLoadQuery は、react-relay の useLazyLoadQuery に、いちばん近い ErrorBoundary が戻した回数を、読み込みのキー (fetchKey) として混ぜる。
// サーバーが戻って ErrorBoundary が子を描き直したとき、失敗を保持している Relay に、送り直させるため。
// 回数は境界ごとなので、ほかの境界の中で読み込み済みのクエリは、読み直さない。
//
// react-relay は、描いた部品の effect が片付けられてから走り直すと、読み込みのキーを変えて読み直す。開発中の StrictMode は、
// 待つ表示から戻るたびに effect を走り直させるので、network-only では、送って待つ表示に戻ることを繰り返す。
// 開発中だけ、effect を片付けたら、描いてある要求の結果をストアから読む (store-or-network)。要求が変われば、サーバーから読む。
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
  const request =
    import.meta.env.DEV && resolved?.fetchPolicy === 'network-only'
      ? JSON.stringify([getRequest(query).params.name, variables, resolved.fetchKey])
      : undefined;
  // loaded は、描いた後に effect を片付けた、network-only の要求。
  const [loaded, setLoaded] = useState<string>();
  if (loaded !== undefined && loaded !== request) {
    setLoaded(undefined);
  }
  const remember = useEffectEvent(() => setLoaded(request));
  useEffect(() => () => remember(), []);

  return useRelayLazyLoadQuery<TQuery>(
    query,
    variables,
    request !== undefined && loaded === request
      ? { ...resolved, fetchPolicy: 'store-or-network' }
      : resolved,
  );
}
