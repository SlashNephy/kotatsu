import {
  Badge,
  Group,
  NumberInput,
  ScrollArea,
  Stack,
  Table,
  Text,
  TextInput,
  Tooltip,
} from '@mantine/core';
import { createFileRoute } from '@tanstack/react-router';
import { startTransition, useState, type ChangeEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, useRelayEnvironment } from 'react-relay';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';

import { useDataChanges } from '../../changes/DataChanges';
import { AdminPage } from '../../admin/AdminPage';
import { Section } from '../../admin/Section';
import { SaveButton, useDrafts, useRequiredTextParse, useSortOrderParse } from '../../admin/Drafts';
import {
  AutoSaveNumberInput,
  AutoSaveSwitch,
  AutoSaveTextInput,
} from '../../settings/AutoSaveFields';
import { mutate } from '../../settings/mutate';
import { useAutoSave } from '../../settings/useAutoSave';
import type {
  ChannelTypeInput,
  servicesChannelTypeMutation,
} from './__generated__/servicesChannelTypeMutation.graphql';
import type { servicesJikkyoChannelMutation } from './__generated__/servicesJikkyoChannelMutation.graphql';
import type { servicesQuery } from './__generated__/servicesQuery.graphql';
import type {
  ServiceInput,
  servicesServiceMutation,
} from './__generated__/servicesServiceMutation.graphql';
import type {
  AnimeChannelInput,
  servicesAnimeChannelMutation,
} from './__generated__/servicesAnimeChannelMutation.graphql';
import { ServiceLabel } from '../../guide/ServiceLabel';

export const Route = createFileRoute('/admin/services')({
  staticData: { narrow: true, settingsNav: true },
  component: ServicesPage,
});

// ServicesPage は、放送波 (チャンネル種別) の表示名と並び順、番組表とライブに出すサービスと並び順を変える、
// 管理者向けの画面 (設計書 10.3)。タイムシフトで録るサービスは、タイムシフトの画面 (/admin/timeshift) で決める。
// しょぼいカレンダーと Annict のチャンネルの対応の上書き (設計書 3.8) と、ニコニコ実況のチャンネルの対応 (設計書 7.4、#1869) も、ここで変える。
// 放送波の表示名と並び順、サービスの並び順のほかの項目は、変えたらその項目だけを保存する (#1740)。並び順は、保存すると
// 一覧が並び替わり、続けて変えにくいので、放送波の表示名と一緒に、保存のボタンでまとめて保存する。
function ServicesPage() {
  const { t } = useTranslation();

  return (
    <AdminPage title={t('admin.services.title')}>
      <ServiceSettings />
    </AdminPage>
  );
}

const query = graphql`
  query servicesQuery {
    channelTypes {
      type
      displayName
      sortOrder
    }
    # 上流から消えたサービスも、マークを付けて出す。非表示のマークや並び順を修正できるようにしておく (#1973)。
    services(includeHidden: true, includeGone: true) {
      id
      networkId
      serviceId
      name
      logoUrl
      hidden
      sortOrder
      gone
      channelType {
        displayName
      }
    }
    systemSettings {
      animeLinkingEnabled
      jikkyoChannels {
        networkId
        serviceId
        channelId
      }
    }
    animeChannels {
      serviceId
      definitionName
      importedSyobocalChannelId
      importedAnnictChannelId
      syobocalChannelIdOverride
      annictChannelIdOverride
    }
  }
`;

function ServiceSettings() {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  // fetchKey を変えると、読み直す。読み直す間も画面を出したままにするため、transition の中で変える。
  const [fetchKey, setFetchKey] = useState(0);
  // ほかの管理者が変えたら、読み直す (#869)。
  const adminChanges = useDataChanges(['ADMIN']);
  const data = useLazyLoadQuery<servicesQuery>(
    query,
    {},
    { fetchKey: `${fetchKey}:${adminChanges}`, fetchPolicy: 'store-and-network' },
  );
  const refresh = () => startTransition(() => setFetchKey((key) => key + 1));
  const { save } = useAutoSave();

  const updateChannelType = (type: string, input: ChannelTypeInput) =>
    mutate<servicesChannelTypeMutation>(
      environment,
      graphql`
        mutation servicesChannelTypeMutation($type: String!, $input: ChannelTypeInput!) {
          updateChannelType(type: $type, input: $input) {
            type
            displayName
            sortOrder
          }
        }
      `,
      { type, input },
    );
  const updateService = (id: string, input: ServiceInput) =>
    mutate<servicesServiceMutation>(
      environment,
      graphql`
        mutation servicesServiceMutation($id: ID!, $input: ServiceInput!) {
          updateService(id: $id, input: $input) {
            id
            hidden
            sortOrder
          }
        }
      `,
      { id, input },
    );
  const saveService = (id: string, input: ServiceInput) =>
    save(async () => {
      await updateService(id, input);
      refresh();
    });

  // 放送波の表示名と並び順、サービスの並び順は、保存のボタンでまとめて保存する。保存できたら、読み直してから打った値を破棄し、
  // 保存した値を出す。放送波は ID を持たず、保存の応答で一覧の行が変わらないので、先に破棄すると、保存する前の値が一瞬見える。
  const reload = () =>
    fetchQuery(environment, query, {}, { fetchPolicy: 'network-only' }).toPromise();
  const channelTypeNames = useDrafts(useRequiredTextParse());
  const channelTypeOrders = useDrafts(useSortOrderParse(false));
  const serviceOrders = useDrafts(useSortOrderParse(true));
  const savedChannelType = (type: string) =>
    data.channelTypes.find((channelType) => channelType.type === type);
  const channelTypeNameChanges = channelTypeNames.changes(
    (type) => savedChannelType(type)?.displayName ?? '',
  );
  const channelTypeOrderChanges = channelTypeOrders.changes(
    (type) => savedChannelType(type)?.sortOrder ?? null,
  );
  const serviceOrderChanges = serviceOrders.changes(
    (id) => data.services.find((service) => service.id === id)?.sortOrder ?? null,
  );
  const saveChannelTypes = () =>
    void save(async () => {
      // 種別ごとに、変えた表示名と並び順を 1 回で送る。
      const inputs = new Map<string, ChannelTypeInput>();
      for (const change of channelTypeNameChanges) {
        inputs.set(change.id, { ...inputs.get(change.id), displayName: change.value });
      }
      for (const change of channelTypeOrderChanges) {
        if (change.value !== null) {
          inputs.set(change.id, { ...inputs.get(change.id), sortOrder: change.value });
        }
      }
      for (const [type, input] of inputs) {
        await updateChannelType(type, input);
      }
      await reload();
      channelTypeNames.reset();
      channelTypeOrders.reset();
    });
  // nameField は、表示名の欄に渡す値。TextInput は、変えたときにイベントを渡す。
  const nameField = (type: string, saved: string) => {
    const field = channelTypeNames.field(type, saved);

    return {
      value: String(field.value),
      error: field.error,
      onChange: (event: ChangeEvent<HTMLInputElement>) => field.onChange(event.currentTarget.value),
    };
  };
  const saveServiceOrders = () =>
    void save(async () => {
      for (const change of serviceOrderChanges) {
        await updateService(
          change.id,
          change.value === null ? { resetSortOrder: true } : { sortOrder: change.value },
        );
      }
      await reload();
      serviceOrders.reset();
    });
  const saveAnimeChannel = (serviceId: string, input: AnimeChannelInput) =>
    save(async () => {
      await mutate<servicesAnimeChannelMutation>(
        environment,
        graphql`
          mutation servicesAnimeChannelMutation($serviceId: ID!, $input: AnimeChannelInput!) {
            updateAnimeChannel(serviceId: $serviceId, input: $input) {
              serviceId
              syobocalChannelIdOverride
              annictChannelIdOverride
            }
          }
        `,
        { serviceId, input },
      );
      refresh();
    });

  // saveJikkyoChannel は、サービスとニコニコ実況のチャンネルの対応を保存する (#1869)。null なら、対応を消して同梱の対応表に戻す。
  const saveJikkyoChannel = (
    service: { networkId: number; serviceId: number },
    channelId: string | null,
  ) =>
    save(async () => {
      await mutate<servicesJikkyoChannelMutation>(
        environment,
        graphql`
          mutation servicesJikkyoChannelMutation($input: SystemSettingsInput!) {
            updateSystemSettings(input: $input) {
              jikkyoChannels {
                networkId
                serviceId
                channelId
              }
            }
          }
        `,
        {
          input: {
            jikkyoChannels: [
              { networkId: service.networkId, serviceId: service.serviceId, channelId },
            ],
          },
        },
      );
      refresh();
    });

  return (
    <Stack gap="md">
      <Section title={t('admin.system.channelTypes')}>
        <Table verticalSpacing="xs" striped withRowBorders={false}>
          <Table.Thead bg="var(--kotatsu-table-header)">
            <Table.Tr>
              <Table.Th>{t('admin.system.channelTypeColumn')}</Table.Th>
              <Table.Th>{t('admin.system.channelTypeName')}</Table.Th>
              <Table.Th w={96}>{t('admin.system.channelTypeOrder')}</Table.Th>
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {data.channelTypes.map((channelType) => (
              <Table.Tr key={channelType.type} data-channel-type={channelType.type}>
                <Table.Td>
                  <Text fw={600} style={{ whiteSpace: 'nowrap' }}>
                    {channelType.type}
                  </Text>
                </Table.Td>
                <Table.Td>
                  <TextInput
                    size="xs"
                    aria-label={t('admin.system.channelTypeName')}
                    maxLength={32}
                    required
                    {...nameField(channelType.type, channelType.displayName)}
                  />
                </Table.Td>
                <Table.Td>
                  <NumberInput
                    size="xs"
                    w={76}
                    aria-label={t('admin.system.channelTypeOrder')}
                    min={0}
                    max={10000}
                    allowDecimal={false}
                    clampBehavior="none"
                    {...channelTypeOrders.field(channelType.type, channelType.sortOrder ?? '')}
                  />
                </Table.Td>
              </Table.Tr>
            ))}
          </Table.Tbody>
        </Table>
        <SaveButton
          label={t('admin.system.channelTypes')}
          disabled={
            channelTypeNameChanges.length + channelTypeOrderChanges.length === 0 ||
            channelTypeNames.invalid ||
            channelTypeOrders.invalid
          }
          onSave={saveChannelTypes}
        />
      </Section>

      <Section title={t('admin.system.services')}>
        <Text size="sm" c="dimmed">
          {t('admin.system.servicesDescription')}
        </Text>
        <ScrollArea.Autosize mah={480}>
          <Table verticalSpacing="xs" striped withRowBorders={false} stickyHeader>
            <Table.Thead bg="var(--kotatsu-table-header)">
              <Table.Tr>
                <Table.Th>{t('admin.system.serviceColumn')}</Table.Th>
                <Table.Th w={80} style={{ whiteSpace: 'nowrap' }}>
                  {t('admin.system.serviceHidden')}
                </Table.Th>
                <Table.Th w={96} style={{ whiteSpace: 'nowrap' }}>
                  {t('admin.system.serviceOrder')}
                </Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {data.services.map((service) => (
                // 番組表に出さないマークと、並び順の上書き。並び順を空にすると、上書きを消して、リモコンのキーの順に戻す。
                <Table.Tr key={service.id}>
                  {/* サービス名のカラムは、残りの幅だけを使い、収まらない名前は省く。ほかのカラムを押しつぶさないため。 */}
                  <Table.Td w="100%" maw={0}>
                    <ServiceName
                      name={service.name}
                      logoUrl={service.logoUrl}
                      sub={service.channelType.displayName}
                      gone={service.gone}
                      fluid
                    />
                  </Table.Td>
                  <Table.Td>
                    <AutoSaveSwitch
                      size="sm"
                      aria-label={t('admin.system.serviceHidden')}
                      checked={service.hidden}
                      onSave={(hidden) => saveService(service.id, { hidden })}
                    />
                  </Table.Td>
                  <Table.Td>
                    <NumberInput
                      size="xs"
                      w={76}
                      aria-label={t('admin.system.serviceOrder')}
                      placeholder={t('admin.system.serviceOrderDefault')}
                      min={0}
                      max={10000}
                      allowDecimal={false}
                      clampBehavior="none"
                      {...serviceOrders.field(service.id, service.sortOrder ?? '')}
                    />
                  </Table.Td>
                </Table.Tr>
              ))}
            </Table.Tbody>
          </Table>
        </ScrollArea.Autosize>
        <SaveButton
          label={t('admin.system.services')}
          disabled={serviceOrderChanges.length === 0 || serviceOrders.invalid}
          onSave={saveServiceOrders}
        />
      </Section>

      <Section title={t('admin.system.animeChannels')}>
        <Text size="sm" c="dimmed">
          {t('admin.system.animeChannelsDescription')}
        </Text>
        {!data.systemSettings.animeLinkingEnabled && (
          <Text size="sm" c="dimmed">
            {t('admin.system.animeChannelsDisabled')}
          </Text>
        )}
        <ScrollArea.Autosize mah={480}>
          <Stack gap="xs" data-testid="anime-channels">
            {/* サービスの表示と同じ順に並べる。 */}
            {data.services.flatMap((service) => {
              const channel = data.animeChannels.find((item) => item.serviceId === service.id);
              if (channel === undefined) {
                return [];
              }
              const imported = (id: number | null | undefined) =>
                id == null ? t('admin.system.animeChannelNone') : String(id);

              // しょぼいカレンダーの ChID と Annict のチャンネルの対応の上書き (設計書 3.8)。
              // 欄を空にすると、上書きを消して、saya-definitions から取り込んだ対応 (欄の薄い文字) に戻す。
              return [
                <Group key={channel.serviceId} gap="xs" align="flex-end">
                  <ServiceName
                    name={service.name}
                    logoUrl={service.logoUrl}
                    sub={channel.definitionName ?? service.channelType.displayName}
                    gone={service.gone}
                  />
                  <AutoSaveNumberInput
                    nullable
                    size="xs"
                    w={180}
                    label={t('admin.system.syobocalChannel')}
                    placeholder={imported(channel.importedSyobocalChannelId)}
                    min={1}
                    allowDecimal={false}
                    value={channel.syobocalChannelIdOverride ?? null}
                    onSave={(id) =>
                      saveAnimeChannel(
                        channel.serviceId,
                        id === null ? { resetSyobocalChannelId: true } : { syobocalChannelId: id },
                      )
                    }
                  />
                  <AutoSaveNumberInput
                    nullable
                    size="xs"
                    w={180}
                    label={t('admin.system.annictChannel')}
                    placeholder={imported(channel.importedAnnictChannelId)}
                    min={1}
                    allowDecimal={false}
                    value={channel.annictChannelIdOverride ?? null}
                    onSave={(id) =>
                      saveAnimeChannel(
                        channel.serviceId,
                        id === null ? { resetAnnictChannelId: true } : { annictChannelId: id },
                      )
                    }
                  />
                </Group>,
              ];
            })}
          </Stack>
        </ScrollArea.Autosize>
      </Section>

      {/* ニコニコ実況のチャンネルの対応 (#1869)。前は設定ファイルの jikkyo.channels で渡していた。
          欄を空にすると、対応を消して、同梱した対応表に戻す。 */}
      <Section title={t('admin.system.jikkyoChannels')}>
        <Text size="sm" c="dimmed">
          {t('admin.system.jikkyoChannelsDescription')}
        </Text>
        <ScrollArea.Autosize mah={480}>
          <Stack gap="xs" data-testid="jikkyo-channels">
            {data.services.map((service) => {
              const override = data.systemSettings.jikkyoChannels.find(
                (item) =>
                  item.networkId === service.networkId && item.serviceId === service.serviceId,
              );

              return (
                <Group key={service.id} gap="xs" align="flex-end">
                  <ServiceName
                    name={service.name}
                    logoUrl={service.logoUrl}
                    sub={service.channelType.displayName}
                    gone={service.gone}
                  />
                  <AutoSaveTextInput
                    size="xs"
                    w={180}
                    label={t('admin.system.jikkyoChannel')}
                    placeholder={t('admin.system.jikkyoChannelBundled')}
                    validate={(value) =>
                      value === '' || jikkyoChannelPattern.test(value)
                        ? null
                        : t('admin.system.jikkyoChannelInvalid')
                    }
                    value={override?.channelId ?? ''}
                    onSave={(channelId) =>
                      saveJikkyoChannel(service, channelId === '' ? null : channelId)
                    }
                  />
                </Group>
              );
            })}
          </Stack>
        </ScrollArea.Autosize>
      </Section>
    </Stack>
  );
}

// jikkyoChannelPattern は、実況のチャンネルの ID の形 (jk1 など)。サーバーと同じ。
const jikkyoChannelPattern = /^jk\d{1,6}$/;

// ServiceName は、行の左に出す、サービスの名前とロゴ、その下の小さな説明 sub。
// 上流から消えたサービス (gone) には、説明の横にマークを付ける (#1973)。
function ServiceName({
  name,
  logoUrl,
  sub,
  gone,
  fluid = false,
}: {
  name: string;
  logoUrl: string | null | undefined;
  sub: string;
  gone: boolean;
  // fluid なら、幅を決めず、置いた場所の幅に合わせて、収まらない分を省く。テーブルのセルに置くときに使う。
  fluid?: boolean;
}) {
  const { t } = useTranslation();

  return (
    <Stack gap={0} w={fluid ? undefined : 200} miw={0} pb={fluid ? 0 : 4}>
      <Text size="sm" fw={600} truncate>
        <ServiceLabel name={name} logoUrl={logoUrl} />
      </Text>
      <Group gap={4} wrap="nowrap">
        <Text size="xs" c="dimmed" truncate>
          {sub}
        </Text>
        {gone && (
          <Tooltip label={t('admin.system.serviceGoneDescription')} multiline w={240}>
            <Badge size="xs" variant="light" color="gray">
              {t('admin.system.serviceGone')}
            </Badge>
          </Tooltip>
        )}
      </Group>
    </Stack>
  );
}
