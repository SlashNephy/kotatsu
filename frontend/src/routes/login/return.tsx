import { createFileRoute } from '@tanstack/react-router';

import { afterLoginURL } from '../../auth/returnTo';
import { PageLoader } from '../../futon';

// OIDC でログインすると、サーバーがここへ戻すので、ログインの前に保存した画面か、最初の画面へ移る (#965)。
// 最初の画面へ直に戻すと、その画面の COOP で、MCP のクライアントが開いたポップアップと開いた側のつながりが切れる (設計書 10.4)。
export const Route = createFileRoute('/login/return')({
  beforeLoad: () => window.location.replace(afterLoginURL()),
  component: PageLoader,
});
