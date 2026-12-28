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
import { Antenna, Clapperboard, MessageSquareText, Tv } from 'lucide-react';
import { DataTable, VirtualTableBody } from '../../futon';
import { createFileRoute } from '@tanstack/react-router';
import { startTransition, useRef, useState, type ChangeEvent } from 'react';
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

// rowHeight は、サービスの行の高さの見積もり (px)。サービスの名前と、その下の説明の 2 行に、行の上下の余白を足した高さ。
const rowHeight = 57;

const query = graphql`
  query servicesQuery {
    # 使わない放送波も、有効に戻せるよう出す。
    channelTypes(includeDisabled: true) {
      type
      displayName
      sortOrder
      enabled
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
            enabled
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
  // savingChannelTypes と savingServiceOrders は、保存の途中かどうか。途中は「保存」を押せなくし、同じ変更を 2 回送らない。
  const [savingChannelTypes, setSavingChannelTypes] = useState(false);
  const [savingServiceOrders, setSavingServiceOrders] = useState(false);
  const saveChannelTypes = () => {
    // 送る値を、押したときに決める。保存の途中で打った値は、次の保存まで残す。
    const names = channelTypeNameChanges;
    const orders = channelTypeOrderChanges;
    setSavingChannelTypes(true);
    void save(async () => {
      // 種別ごとに、変えた表示名と並び順を 1 回で送る。
      const inputs = new Map<string, ChannelTypeInput>();
      for (const change of names) {
        inputs.set(change.id, { ...inputs.get(change.id), displayName: change.value });
      }
      for (const change of orders) {
        if (change.value !== null) {
          inputs.set(change.id, { ...inputs.get(change.id), sortOrder: change.value });
        }
      }
      for (const [type, input] of inputs) {
        await updateChannelType(type, input);
      }
      await reload();
      channelTypeNames.discard(names);
      channelTypeOrders.discard(orders);
    }).finally(() => setSavingChannelTypes(false));
  };
  // nameField は、表示名の欄に渡す値。TextInput は、変えたときにイベントを渡す。
  const nameField = (type: string, saved: string) => {
    const field = channelTypeNames.field(type, saved);

    return {
      value: String(field.value),
      error: field.error,
      onChange: (event: ChangeEvent<HTMLInputElement>) => field.onChange(event.currentTarget.value),
    };
  };
  const saveServiceOrders = () => {
    const orders = serviceOrderChanges;
    setSavingServiceOrders(true);
    void save(async () => {
      for (const change of orders) {
        await updateService(
          change.id,
          change.value === null ? { resetSortOrder: true } : { sortOrder: change.value },
        );
      }
      await reload();
      serviceOrders.discard(orders);
    }).finally(() => setSavingServiceOrders(false));
  };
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

  // サービスは百件を超えることがあり、行ごとに入力欄を置くので、3 つのテーブルは見えている行だけを描く。
  const serviceViewport = useRef<HTMLDivElement | null>(null);
  const animeViewport = useRef<HTMLDivElement | null>(null);
  const jikkyoViewport = useRef<HTMLDivElement | null>(null);
  // アニメのチャンネルの対応は、対応のあるサービスだけを、サービスの表示と同じ順に並べる。
  const animeRows = data.services.flatMap((service) => {
    const channel = data.animeChannels.find((item) => item.serviceId === service.id);

    return channel === undefined ? [] : [{ service, channel }];
  });
  const imported = (id: number | null | undefined) =>
    id == null ? t('admin.system.animeChannelNone') : String(id);

  return (
    <Stack gap="md">
      <Section icon={Antenna} title={t('admin.system.channelTypes')}>
        <Text size="sm" c="dimmed">
          {t('admin.system.channelTypesDescription')}
        </Text>
        <DataTable verticalSpacing="xs">
          <Table.Thead>
            <Table.Tr>
              <Table.Th>{t('admin.system.channelTypeColumn')}</Table.Th>
              <Table.Th>{t('admin.system.channelTypeName')}</Table.Th>
              <Table.Th w={96}>{t('admin.system.channelTypeOrder')}</Table.Th>
              <Table.Th w={80} style={{ whiteSpace: 'nowrap' }}>
                {t('admin.system.channelTypeEnabled')}
              </Table.Th>
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {data.channelTypes.map((channelType) => (
              <Table.Tr key={channelType.type} data-channel-type={channelType.type}>
                <Table.Td>
                  <Text fw={700} style={{ whiteSpace: 'nowrap' }}>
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
                {/* 使うかどうかは、サービスの非表示のマークと同じく、変えたらすぐに保存する。 */}
                <Table.Td>
                  <AutoSaveSwitch
                    size="sm"
                    aria-label={t('admin.system.channelTypeEnabledOf', { type: channelType.type })}
                    checked={channelType.enabled}
                    onSave={(enabled) =>
                      save(async () => {
                        await updateChannelType(channelType.type, { enabled });
                        refresh();
                      })
                    }
                  />
                </Table.Td>
              </Table.Tr>
            ))}
          </Table.Tbody>
        </DataTable>
        <SaveButton
          label={t('admin.system.channelTypes')}
          disabled={
            savingChannelTypes ||
            channelTypeNameChanges.length + channelTypeOrderChanges.length === 0 ||
            channelTypeNames.invalid ||
            channelTypeOrders.invalid
          }
          onSave={saveChannelTypes}
        />
      </Section>

      <Section icon={Tv} title={t('admin.system.services')}>
        <Text size="sm" c="dimmed">
          {t('admin.system.servicesDescription')}
        </Text>
        <ScrollArea.Autosize mah={480} overscrollBehavior="contain" viewportRef={serviceViewport}>
          <DataTable verticalSpacing="xs" stickyHeader aria-rowcount={data.services.length + 1}>
            <Table.Thead>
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
            {/* 番組表に出さないマークと、並び順の上書き。並び順を空にすると、上書きを消して、リモコンのキーの順に戻す。 */}
            <VirtualTableBody
              items={data.services}
              viewport={serviceViewport}
              estimateSize={rowHeight}
              columns={3}
              getKey={(service) => service.id}
              renderCells={(service) => (
                <>
                  {/* サービス名のカラムは、残りの幅だけを使い、収まらない名前は省く。ほかのカラムを押しつぶさないため。 */}
                  <Table.Td w="100%" maw={0}>
                    <ServiceName
                      name={service.name}
                      logoUrl={service.logoUrl}
                      sub={service.channelType.displayName}
                      gone={service.gone}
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
                </>
              )}
            />
          </DataTable>
        </ScrollArea.Autosize>
        <SaveButton
          label={t('admin.system.services')}
          disabled={
            savingServiceOrders || serviceOrderChanges.length === 0 || serviceOrders.invalid
          }
          onSave={saveServiceOrders}
        />
      </Section>

      <Section icon={Clapperboard} title={t('admin.system.animeChannels')}>
        <Text size="sm" c="dimmed">
          {t('admin.system.animeChannelsDescription')}
        </Text>
        {!data.systemSettings.animeLinkingEnabled && (
          <Text size="sm" c="dimmed">
            {t('admin.system.animeChannelsDisabled')}
          </Text>
        )}
        <ScrollArea.Autosize mah={480} overscrollBehavior="contain" viewportRef={animeViewport}>
          <DataTable stickyHeader data-testid="anime-channels" aria-rowcount={animeRows.length + 1}>
            <Table.Thead>
              <Table.Tr>
                <Table.Th>{t('admin.system.serviceColumn')}</Table.Th>
                <Table.Th>{t('admin.system.syobocalChannel')}</Table.Th>
                <Table.Th>{t('admin.system.annictChannel')}</Table.Th>
              </Table.Tr>
            </Table.Thead>
            {/* しょぼいカレンダーの ChID と Annict のチャンネルの対応の上書き (設計書 3.8)。
                欄を空にすると、上書きを消して、saya-definitions から取り込んだ対応 (欄の薄い文字) に戻す。 */}
            <VirtualTableBody
              items={animeRows}
              viewport={animeViewport}
              estimateSize={rowHeight}
              columns={3}
              getKey={({ channel }) => channel.serviceId}
              renderCells={({ service, channel }) => (
                <>
                  <Table.Td w="100%" maw={0}>
                    <ServiceName
                      name={service.name}
                      logoUrl={service.logoUrl}
                      sub={channel.definitionName ?? service.channelType.displayName}
                      gone={service.gone}
                    />
                  </Table.Td>
                  <Table.Td>
                    <AutoSaveNumberInput
                      nullable
                      size="xs"
                      w={{ base: 88, sm: 130 }}
                      aria-label={t('admin.system.syobocalChannel')}
                      placeholder={imported(channel.importedSyobocalChannelId)}
                      min={1}
                      allowDecimal={false}
                      value={channel.syobocalChannelIdOverride ?? null}
                      onSave={(id) =>
                        saveAnimeChannel(
                          channel.serviceId,
                          id === null
                            ? { resetSyobocalChannelId: true }
                            : { syobocalChannelId: id },
                        )
                      }
                    />
                  </Table.Td>
                  <Table.Td>
                    <AutoSaveNumberInput
                      nullable
                      size="xs"
                      w={{ base: 88, sm: 130 }}
                      aria-label={t('admin.system.annictChannel')}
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
                  </Table.Td>
                </>
              )}
            />
          </DataTable>
        </ScrollArea.Autosize>
      </Section>

      {/* ニコニコ実況のチャンネルの対応 (#1869)。前は設定ファイルの jikkyo.channels で渡していた。
          欄を空にすると、対応を消して、同梱した対応表に戻す。 */}
      <Section icon={MessageSquareText} title={t('admin.system.jikkyoChannels')}>
        <Text size="sm" c="dimmed">
          {t('admin.system.jikkyoChannelsDescription')}
        </Text>
        <ScrollArea.Autosize mah={480} overscrollBehavior="contain" viewportRef={jikkyoViewport}>
          <DataTable
            stickyHeader
            data-testid="jikkyo-channels"
            aria-rowcount={data.services.length + 1}
          >
            <Table.Thead>
              <Table.Tr>
                <Table.Th>{t('admin.system.serviceColumn')}</Table.Th>
                <Table.Th w={190} style={{ whiteSpace: 'nowrap' }}>
                  {t('admin.system.jikkyoChannel')}
                </Table.Th>
              </Table.Tr>
            </Table.Thead>
            <VirtualTableBody
              items={data.services}
              viewport={jikkyoViewport}
              estimateSize={rowHeight}
              columns={2}
              getKey={(service) => service.id}
              renderCells={(service) => {
                const override = data.systemSettings.jikkyoChannels.find(
                  (item) =>
                    item.networkId === service.networkId && item.serviceId === service.serviceId,
                );

                return (
                  <>
                    <Table.Td w="100%" maw={0}>
                      <ServiceName
                        name={service.name}
                        logoUrl={service.logoUrl}
                        sub={service.channelType.displayName}
                        gone={service.gone}
                      />
                    </Table.Td>
                    <Table.Td>
                      <AutoSaveTextInput
                        size="xs"
                        w={170}
                        aria-label={t('admin.system.jikkyoChannel')}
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
                    </Table.Td>
                  </>
                );
              }}
            />
          </DataTable>
        </ScrollArea.Autosize>
      </Section>
    </Stack>
  );
}

// jikkyoChannelPattern は、実況のチャンネルの ID の形 (jk1 など)。サーバーと同じ。
const jikkyoChannelPattern = /^jk\d{1,6}$/;

// ServiceName は、テーブルの行の左のセルに出す、サービスの名前とロゴ、その下の小さな説明 sub。セルの幅に収まらない分は省く。
// 上流から消えたサービス (gone) には、説明の横にマークを付ける (#1973)。
function ServiceName({
  name,
  logoUrl,
  sub,
  gone,
}: {
  name: string;
  logoUrl: string | null | undefined;
  sub: string;
  gone: boolean;
}) {
  const { t } = useTranslation();

  return (
    <Stack gap={0} miw={0}>
      <Text size="sm" fw={700} truncate>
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
