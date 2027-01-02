import { Alert, Button, Group, Loader, Stack, Text } from '@mantine/core';
import { TriangleAlert } from 'lucide-react';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, useRelayEnvironment } from 'react-relay';

import type { ConditionsForm } from '../conditions/form';
import { ProgramTitle, zonedFormat } from '../futon';
import type {
  RuleRelaxationsQuery,
  RuleRelaxationsQuery$data,
} from './__generated__/RuleRelaxationsQuery.graphql';
import { toInput, type RuleForm } from './form';
import { relaxationsOf, type Relaxation } from './relaxations';

const query = graphql`
  query RuleRelaxationsQuery($input: RuleInput!) {
    previewRule(input: $input, first: 20) {
      edges {
        node {
          name
          startAt
          service {
            name
          }
        }
      }
      pageInfo {
        hasNextPage
      }
    }
  }
`;

const programTime = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

type Found = { relaxation: Relaxation; programs: RuleRelaxationsQuery$data['previewRule'] };

type Props = {
  // rule は、保存してあるルール。入力の途中の条件ではなく、止まったと判断した条件をゆるめる。
  rule: RuleForm;
  missedCount: number;
  workTitle: string | null | undefined;
  onApply: (patch: Partial<ConditionsForm>) => void;
};

// RuleRelaxations は、止まったルールの条件をゆるめると一致する番組を、候補として出す (設計書 4.3、#3276)。
export function RuleRelaxations({ rule, missedCount, workTitle, onApply }: Props) {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  // state は、探し終えた結果と、そのときの候補 (key)。
  const [state, setState] = useState<{ key: string; result: Found[] | 'error' } | null>(null);
  // ルールを読み直すたびに作り直される入力で探し直さないよう、内容で比較する。
  const key = JSON.stringify(
    relaxationsOf(rule, workTitle).map((relaxation) => ({
      relaxation,
      input: toInput({ ...rule, ...relaxation.patch }),
    })),
  );

  // found は、一致する番組のあった候補。探している間は null。候補が変わったら、前の候補の結果は出さない。
  const found = state?.key === key ? state.result : null;
  // searchable は、ゆるめられる条件があるかどうか。なければ何も探していないので、見つからないとは書かない。
  const searchable = key !== '[]';

  useEffect(() => {
    let cancelled = false;
    const candidates = JSON.parse(key) as {
      relaxation: Relaxation;
      input: ReturnType<typeof toInput>;
    }[];
    Promise.all(
      candidates.map(async ({ relaxation, input }) => {
        const data = await fetchQuery<RuleRelaxationsQuery>(
          environment,
          query,
          { input },
          { fetchPolicy: 'network-only' },
        ).toPromise();

        return data === undefined ? [] : [{ relaxation, programs: data.previewRule }];
      }),
    ).then(
      (results) => {
        if (!cancelled) {
          setState({
            key,
            result: results.flat().filter(({ programs }) => programs.edges.length > 0),
          });
        }
      },
      () => {
        if (!cancelled) {
          setState({ key, result: 'error' });
        }
      },
    );

    return () => {
      cancelled = true;
    };
  }, [environment, key]);

  return (
    <Alert
      color="amber"
      icon={<TriangleAlert size={16} />}
      title={
        missedCount > 1
          ? t('rules.activity.missed', { missed: missedCount })
          : t('rules.activity.missedOnce')
      }
    >
      {!searchable ? null : found === null ? (
        <Loader size="xs" />
      ) : found === 'error' ? (
        <Text size="sm">{t('rules.relaxations.error')}</Text>
      ) : found.length === 0 ? (
        <Text size="sm">{t('rules.relaxations.none')}</Text>
      ) : (
        <Stack gap="xs">
          <Text size="sm">{t('rules.relaxations.description')}</Text>
          {found.map(({ relaxation, programs }) => {
            const first = programs.edges[0]!.node;

            return (
              <Group key={relaxation.kind} justify="space-between" gap="xs">
                <Stack gap={0} flex="1 1 16em">
                  <Text size="sm" fw={700}>
                    {t(`rules.relaxations.kinds.${relaxation.kind}`, { title: workTitle })}
                  </Text>
                  <Text size="xs">
                    {programTime.format(Date.parse(first.startAt))} {first.service.name}{' '}
                    <ProgramTitle name={first.name} />
                  </Text>
                  <Text size="xs">
                    {t(
                      programs.pageInfo.hasNextPage
                        ? 'rules.relaxations.countOrMore'
                        : 'rules.relaxations.count',
                      { matches: programs.edges.length },
                    )}
                  </Text>
                </Stack>
                <Button
                  size="xs"
                  variant="default"
                  aria-label={t('rules.relaxations.applyLabel', {
                    kind: t(`rules.relaxations.kinds.${relaxation.kind}`, { title: workTitle }),
                  })}
                  onClick={() => onApply(relaxation.patch)}
                >
                  {t('rules.relaxations.apply')}
                </Button>
              </Group>
            );
          })}
        </Stack>
      )}
    </Alert>
  );
}
