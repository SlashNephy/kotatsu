import { ActionIcon, Tooltip } from '@mantine/core';
import { notifications } from '@mantine/notifications';
import { Star } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';

import { toHalfWidth } from '../futon';

import type { PinButtonMutation } from './__generated__/PinButtonMutation.graphql';
import classes from './PinButton.module.css';

type Props = {
  serviceId: string;
  serviceName: string;
  pinned: boolean;
  // size は、ボタンの大きさ。数を渡すと、その px にする。
  size?: 'xs' | 'sm' | 'md' | number;
};

// PinButton は、サービスをお気に入りに追加するか外す、星のボタン (#485)。画面では「お気に入り」と呼び、コードと API では pinned と呼ぶ。
// お気に入りはユーザーごとに保存し、端末をまたいで同期する。
// 押した後は、ピン留めしたサービスの一覧 (pinnedServices) を、返ってきたものに置き換える。
export function PinButton({ serviceId, serviceName, pinned, size = 'sm' }: Props) {
  const { t } = useTranslation();
  const [commit, inFlight] = useMutation<PinButtonMutation>(graphql`
    mutation PinButtonMutation($id: ID!, $pinned: Boolean!) {
      setServicePinned(id: $id, pinned: $pinned) {
        id
      }
    }
  `);
  const fail = () => {
    notifications.show({ message: t('recordings.actionError'), color: 'red', role: 'alert' });
  };
  const label = t(pinned ? 'pin.unpin' : 'pin.pin', { name: toHalfWidth(serviceName) });

  return (
    <Tooltip label={label}>
      <ActionIcon
        variant="subtle"
        color={pinned ? 'amber' : 'gray'}
        size={size}
        aria-label={label}
        aria-pressed={pinned}
        loading={inFlight}
        onClick={() =>
          commit({
            variables: { id: serviceId, pinned: !pinned },
            onCompleted: (_, errors) => {
              if (errors != null && errors.length > 0) {
                fail();
              }
            },
            onError: fail,
            updater: (store) => {
              const services = store.getPluralRootField('setServicePinned');
              if (services !== null) {
                store.getRoot().setLinkedRecords(services, 'pinnedServices');
              }
            },
          })
        }
      >
        {/* ボタンの color に任せると、テーマによって茶色や白に寄るので、星の色は両テーマで同じ黄色にする。 */}
        {/* ライトテーマでは、黄色の星が白いカードと見分けにくいので、濃い輪郭を付ける (#2543)。 */}
        {pinned ? (
          <Star size={16} className={classes.pinned} aria-hidden />
        ) : (
          <Star size={16} aria-hidden />
        )}
      </ActionIcon>
    </Tooltip>
  );
}
