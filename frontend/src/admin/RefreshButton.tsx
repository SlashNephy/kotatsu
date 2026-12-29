import { Alert, Button, Group, Stack } from '@mantine/core';
import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, useRelayEnvironment, type GraphQLTaggedNode } from 'react-relay';
import type { OperationType, Subscription, VariablesOf } from 'relay-runtime';

type RefreshState = 'idle' | 'refreshing' | 'failed';

// useRefresh は、画面のクエリ query をサーバーから読み直す関数と、読み直しの様子を返す (#2555)。
// 読み直した値はストアに入り、同じクエリを store-and-network で読んでいる画面が描き直す。失敗したら、ストアの値 (前に読んだ値) を残す。
// data は、画面が今出しているクエリの結果。ほかの経路 (データの変更の通知など) で新しい値に変わったら、失敗の表示を消す。
export function useRefresh<TQuery extends OperationType>(
  query: GraphQLTaggedNode,
  variables: VariablesOf<TQuery>,
  data: TQuery['response'],
): { refresh: () => void; state: RefreshState } {
  const environment = useRelayEnvironment();
  const [state, setState] = useState<RefreshState>('idle');
  // shown は、失敗を示したときに出していた結果。値が変われば、前に読んだ値ではなくなる。
  const [shown, setShown] = useState(data);
  if (shown !== data) {
    setShown(data);
    if (state === 'failed') {
      setState('idle');
    }
  }
  // subscription は、読み直している要求。続けて押したら、前の要求を取り消し、後の要求の結果だけを示す。
  const subscription = useRef<Subscription | null>(null);
  useEffect(() => () => subscription.current?.unsubscribe(), []);
  const refresh = () => {
    subscription.current?.unsubscribe();
    setState('refreshing');
    subscription.current = fetchQuery<TQuery>(environment, query, variables, {
      fetchPolicy: 'network-only',
    }).subscribe({
      complete: () => setState('idle'),
      error: () => setState('failed'),
    });
  };

  return { refresh, state };
}

// RefreshButton は、管理の画面の「再読み込み」。読み直している間はボタンを読み込み中にし、失敗したら、ボタンの近くに、
// 表示しているのが前に読んだ値だと示す (#2555)。
export function RefreshButton({ refresh, state }: { refresh: () => void; state: RefreshState }) {
  const { t } = useTranslation();

  return (
    <Stack gap="xs" align="flex-end">
      <Group justify="flex-end">
        <Button
          size="compact-sm"
          variant="default"
          loading={state === 'refreshing'}
          aria-busy={state === 'refreshing'}
          onClick={refresh}
        >
          {t('admin.system.refresh')}
        </Button>
      </Group>
      {state === 'failed' && (
        <Alert color="amber" role="alert" py="xs" w="100%">
          {t('admin.system.refreshFailed')}
        </Alert>
      )}
    </Stack>
  );
}
