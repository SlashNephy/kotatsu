import { Anchor } from '@mantine/core';
import { useRouter } from '@tanstack/react-router';
import { useTranslation } from 'react-i18next';

import { notifyActionDone, notifyActionFailed } from '../futon';

// useWorkNotice は、作品の一覧 (見たいリスト、フォロー中の人が見ている作品、アニメ、ドラマ) で、ルールを作成した結果と、
// 録画予約の失敗を通知する関数を返す。
export function useWorkNotice() {
  const { t } = useTranslation();
  const router = useRouter();

  return {
    ruleCreated: (rule: { id: string; name: string }) => {
      const to = { to: '/rules/$ruleId', params: { ruleId: rule.id } } as const;
      notifyActionDone(
        <>
          {t('reservations.wishlist.ruleCreated', { name: rule.name })}{' '}
          {/* 通知はルーターの外に描くので、Link を使わずに移る。 */}
          <Anchor
            size="sm"
            href={router.buildLocation(to).href}
            onClick={(event) => {
              if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) {
                return;
              }
              event.preventDefault();
              void router.navigate(to);
            }}
          >
            {t('reservations.wishlist.openRule')}
          </Anchor>
        </>,
        { hasLink: true },
      );
    },
    failed: (kind: 'rule' | 'reserve' | 'refresh') =>
      notifyActionFailed(t(`reservations.wishlist.error.${kind}`)),
  };
}
