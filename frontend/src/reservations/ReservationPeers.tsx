import { Anchor, Text, type TextProps } from '@mantine/core';
import { Link } from '@tanstack/react-router';
import { Fragment } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useFragment } from 'react-relay';

import { splitProgramMarks, toHalfWidth, zonedFormat } from '../futon';
import { broadcastDay, dateOf } from '../guide/layout';
import type { ReservationPeers_assignment$key } from './__generated__/ReservationPeers_assignment.graphql';

// dateTimeFormat は、相手の予約の放送の日時。
const dateTimeFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// ReservationPeers は、競合か一部のみの予約が、チューナーを取り合っている相手の予約を、番組名と局名で並べる (#1502、設計書 4.5)。
// 同じ名前の相手を見分けられるよう、放送の日時と予約の種類も添え、相手ごとに番組表で開けるようにする (#2559)。
// 開くだけで、予約は変えない。
// どの予約を外せば録れるかが分かるよう、ただ時間が重なるだけの予約ではなく、neko の割り当てで取り合っている予約だけを出す。
// 相手のない予約では、何も描かない。
export function ReservationPeers({
  assignment,
  ...props
}: { assignment: ReservationPeers_assignment$key } & TextProps) {
  const { t } = useTranslation();
  const { peers } = useFragment(
    graphql`
      fragment ReservationPeers_assignment on ReservationAssignment {
        peers {
          id
          name
          kind
          startAt
          service {
            name
            channelType {
              type
            }
          }
        }
      }
    `,
    assignment,
  );
  if (peers.length === 0) {
    return null;
  }
  const links = peers.map((peer, index) => {
    const start = Date.parse(peer.startAt);
    const label = t('reservations.peerDetail', {
      // 一覧の番組名と同じく半角にそろえ、並べて読みやすいよう囲み文字は外す。
      name:
        peer.name === ''
          ? t('reservations.untitled')
          : toHalfWidth(splitProgramMarks(peer.name).name),
      service: toHalfWidth(peer.service.name),
      date: dateTimeFormat.format(start),
      kind: t(`reservations.kind.${peer.kind}`, { defaultValue: peer.kind }),
    });

    return (
      <Fragment key={peer.id}>
        {index > 0 && t('reservations.peerSeparator')}
        <Anchor
          inherit
          c="inherit"
          underline="always"
          renderRoot={(linkProps) => (
            <Link
              {...linkProps}
              to="/guide"
              search={{
                date: dateOf(broadcastDay(start).from),
                type: peer.service.channelType.type,
                reservation: peer.id,
              }}
            />
          )}
        >
          {label}
        </Anchor>
      </Fragment>
    );
  });

  return (
    <Text size="xs" c="amber" {...props}>
      {t('reservations.peers', { peers: '' })}
      {links}
    </Text>
  );
}
