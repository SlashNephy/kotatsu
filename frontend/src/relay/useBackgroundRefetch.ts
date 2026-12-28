import { useEffect, useRef, useState } from 'react';
import { fetchQuery, useRelayEnvironment, type GraphQLTaggedNode } from 'react-relay';
import type { OperationType, VariablesOf } from 'relay-runtime';

import { retryDelayMs } from './connection';
import { graphQLErrorDetails } from './environment';

// Refetch は、裏で読み直す 1 回分。variables で読み、読めたら onLoaded を呼ぶ。
export type Refetch<TQuery extends OperationType> = {
  variables: VariablesOf<TQuery>;
  onLoaded: () => void;
};

// permanentCodes は、読み直しても通らない失敗のエラーコード。画面は、ログインしていないことや、対象がなくなったことを示す。
const permanentCodes = new Set<string | undefined>(['UNAUTHENTICATED', 'NOT_FOUND']);

// useBackgroundRefetch は、今の画面を出したまま query を読み直す関数を返す (#2814)。
// 変数を変えて useLazyLoadQuery に読ませると、失敗が描画中の例外になり、ErrorBoundary が再生中のプレイヤーごと置き換える。
// 先に裏で読み、読めてから onLoaded で変数を変えれば、useLazyLoadQuery はストアの値を使うので、失敗しても今の画面が残る。
// 読めなければ、間隔を延ばしながら、読めるまで読み直す。next は読み直すたびに呼ぶので、時刻などの変数を決め直せる。
// 読み直しても通らない失敗なら、描画中の例外にして、ErrorBoundary に理由を示させる。
// 画面のバージョンが古くて拒否されたら、再読み込みするまで通らないので、読み直しをやめる。
// 再読み込みは通知 (clientOutdated.tsx) が促すので、今の画面と再生中の映像は残す (#2864)。
// 読み直している間と、次の読み直しを待つ間に呼んでも、重ねて読まない。
export function useBackgroundRefetch<TQuery extends OperationType>(
  query: GraphQLTaggedNode,
  next: () => Refetch<TQuery>,
): () => void {
  const environment = useRelayEnvironment();
  const [permanentError, setPermanentError] = useState<Error | null>(null);
  // cancel は、読み直しているか、次の読み直しを待っている間だけ、それをやめる関数を持つ。
  const cancel = useRef<(() => void) | null>(null);
  useEffect(
    () => () => {
      cancel.current?.();
      cancel.current = null;
    },
    [],
  );

  const start = (failures: number) => {
    const { variables, onLoaded } = next();
    const subscription = fetchQuery<TQuery>(environment, query, variables).subscribe({
      complete: () => {
        cancel.current = null;
        onLoaded();
      },
      error: (error: Error) => {
        const { code } = graphQLErrorDetails(error);
        if (code === 'CLIENT_OUTDATED') {
          // 空の関数を残し、次に呼ばれても読まないようにする。
          cancel.current = () => undefined;

          return;
        }
        if (permanentCodes.has(code)) {
          cancel.current = null;
          setPermanentError(error);

          return;
        }
        const timer = setTimeout(() => start(failures + 1), retryDelayMs(failures, Math.random()));
        cancel.current = () => clearTimeout(timer);
      },
    });
    // 同期で終わったときは、上の処理が cancel を決めているので、上書きしない。
    if (!subscription.closed) {
      cancel.current = () => subscription.unsubscribe();
    }
  };

  if (permanentError !== null) {
    throw permanentError;
  }

  return () => {
    if (cancel.current === null) {
      start(0);
    }
  };
}
