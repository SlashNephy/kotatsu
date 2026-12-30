import { useRouterState } from '@tanstack/react-router';
import { useEffect, useRef } from 'react';
import { fetchQuery, graphql, useRelayEnvironment } from 'react-relay';
import type { Environment } from 'relay-runtime';

import type { ViewerSwitchGuardQuery } from './__generated__/ViewerSwitchGuardQuery.graphql';
import { noticeViewer, watchOtherTabs } from './viewerSwitch';

const viewerSwitchGuardQuery = graphql`
  query ViewerSwitchGuardQuery {
    viewer {
      id
    }
  }
`;

// checkViewer は、今のセッションのユーザーを読み、開いたときと違えば読み直す。
// 読めないとき (オフラインやログアウトの後) は、何もしない。ログアウトは、変更の購読が気づく。
function checkViewer(environment: Environment): () => void {
  const subscription = fetchQuery<ViewerSwitchGuardQuery>(
    environment,
    viewerSwitchGuardQuery,
    {},
    { fetchPolicy: 'network-only' },
  ).subscribe({
    next: (data) => noticeViewer(environment, data.viewer.id),
    error: () => undefined,
  });

  return () => subscription.unsubscribe();
}

// ViewerSwitchGuard は、ほかのタブで別のユーザーに切り替わったら、このタブを読み直す (#3326)。ログインしている間だけ置く。
// ほかのタブからの通知のほかに、画面を移ったときと、タブが前面に戻ったときにも確認する。凍結されていたタブには、通知が届かないことがある。
export function ViewerSwitchGuard() {
  const environment = useRelayEnvironment();
  const pathname = useRouterState({ select: (state) => state.location.pathname });
  useEffect(() => watchOtherTabs(environment), [environment]);
  // 開いたときのユーザーは ViewerGate が読んでいるので、画面を移ったときだけ確認する。
  const checkedPathname = useRef(pathname);
  useEffect(() => {
    if (checkedPathname.current === pathname) {
      return;
    }
    checkedPathname.current = pathname;

    return checkViewer(environment);
  }, [environment, pathname]);
  useEffect(() => {
    let cancel = () => {};
    const onVisible = () => {
      if (document.visibilityState === 'visible') {
        cancel();
        cancel = checkViewer(environment);
      }
    };
    document.addEventListener('visibilitychange', onVisible);

    return () => {
      cancel();
      document.removeEventListener('visibilitychange', onVisible);
    };
  }, [environment]);

  return null;
}
