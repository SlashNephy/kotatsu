import { Anchor, Badge, Group, Text } from '@mantine/core';
import { Link } from '@tanstack/react-router';
import { useTranslation } from 'react-i18next';
import { graphql, useFragment } from 'react-relay';

import { ProgramTitle, zonedFormat } from '../futon';
import type { RuleActivity_rule$key } from './__generated__/RuleActivity_rule.graphql';

const fragment = graphql`
  fragment RuleActivity_rule on Rule {
    enabled
    activity {
      state
      missedCount
      lastRecorded {
        name
        startAt
        recordingId
      }
    }
  }
`;

const dateFormat = zonedFormat({ month: 'numeric', day: 'numeric', weekday: 'short' });

// RuleActivity は、止まったルールと終わったルールに、その状態と理由、最後に録った録画を示す (設計書 4.3、#3276)。
// どちらでもないルールと、無効にしたルールでは何も出さない。linked が false なら、録画へのリンクを文字だけにする。
export function RuleActivity({ rule, linked }: { rule: RuleActivity_rule$key; linked: boolean }) {
  const { t } = useTranslation();
  const { enabled, activity } = useFragment(fragment, rule);
  if (!enabled || activity == null) {
    return null;
  }
  const { name, startAt, recordingId } = activity.lastRecorded;
  const stalled = activity.state === 'STALLED';
  const reason = !stalled
    ? t('rules.activity.endedReason')
    : activity.missedCount > 1
      ? t('rules.activity.missed', { missed: activity.missedCount })
      : t('rules.activity.missedOnce');
  const last = (
    <>
      {t('rules.activity.last', { date: dateFormat.format(Date.parse(startAt)) })}{' '}
      <ProgramTitle name={name} />
    </>
  );

  return (
    <Group gap={6} align="baseline">
      <Badge color={stalled ? 'amber' : 'gray'} variant="light" size="sm">
        {t(stalled ? 'rules.activity.stalled' : 'rules.activity.ended')}
      </Badge>
      <Text size="xs" c={stalled ? 'amber' : 'dimmed'}>
        {reason}
      </Text>
      {linked && recordingId != null ? (
        <Anchor
          size="xs"
          c="dimmed"
          renderRoot={(props) => (
            <Link {...props} to="/recordings/$recordingId" params={{ recordingId }} />
          )}
        >
          {last}
        </Anchor>
      ) : (
        <Text size="xs" c="dimmed">
          {last}
        </Text>
      )}
    </Group>
  );
}
