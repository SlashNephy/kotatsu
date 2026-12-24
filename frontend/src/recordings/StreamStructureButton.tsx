import { Badge, Button, Group, Modal, Stack, Table, Tabs, Text, Title } from '@mantine/core';
import { Tv, Network as NetworkIcon, RadioTower } from 'lucide-react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';

import { DataTable } from '../futon';
import { streamTypeName } from './streamQuality';

// StreamStructure は、録画した TS のストリームの構成 (#2790)。GraphQL の StreamStructure と同じ形。
export type StreamStructure = {
  readonly transportStreamId: number | null | undefined;
  readonly programs: readonly {
    readonly number: number;
    readonly pmtPid: number;
    readonly pcrPid: number;
    readonly cas: readonly { readonly systemId: number; readonly pid: number }[];
    readonly streams: readonly {
      readonly pid: number;
      readonly streamType: number;
      readonly componentTag: number | null | undefined;
    }[];
  }[];
  readonly network:
    | {
        readonly networkId: number;
        readonly name: string;
        readonly transportStreams: readonly {
          readonly transportStreamId: number;
          readonly originalNetworkId: number;
          readonly satelliteFrequencyKHz: number | null | undefined;
          readonly terrestrial:
            | {
                readonly areaCode: number;
                readonly guardInterval: number;
                readonly transmissionMode: number;
                readonly frequenciesMHz: readonly number[];
              }
            | null
            | undefined;
          readonly services: readonly {
            readonly serviceId: number;
            readonly serviceType: number;
          }[];
        }[];
      }
    | null
    | undefined;
  readonly services: readonly {
    readonly serviceId: number;
    readonly serviceType: number | null | undefined;
    readonly providerName: string;
    readonly name: string;
    readonly freeCaMode: boolean;
  }[];
  readonly broadcaster:
    | {
        readonly originalNetworkId: number;
        readonly broadcastViewPropriety: boolean;
        readonly siParameters: readonly SIParameter[];
        readonly broadcasters: readonly {
          readonly broadcasterId: number;
          readonly name: string;
          readonly siParameters: readonly SIParameter[];
        }[];
      }
    | null
    | undefined;
};

type SIParameter = {
  readonly parameterVersion: number;
  readonly updateTime: string;
  readonly tables: readonly { readonly tableId: number; readonly description: string }[];
};

// hex は、値を 0x10 のように 16 進で書く。
const hex = (n: number, digits: number) =>
  `0x${n.toString(16).toUpperCase().padStart(digits, '0')}`;

// idText は、ID を 16 進と 10 進で並べて書く。サービス ID は、局の案内で 10 進を使うことが多いので、両方を出す。
const idText = (n: number) => `${hex(n, 4)} (${n})`;

// guardIntervals と transmissionModes は、地上分配システム記述子の値の名前 (ARIB STD-B10)。
const guardIntervals = ['1/32', '1/16', '1/8', '1/4'];
const transmissionModes = ['Mode 1', 'Mode 2', 'Mode 3'];

// tableNames は、SI 伝送パラメータ記述子の table_id の名前。名前のないものは 16 進で書く。
const tableNames: Readonly<Record<number, string>> = {
  0x40: 'NIT',
  0x42: 'SDT',
  0x46: 'SDT (other)',
  0x4e: 'EIT [p/f]',
  0x4f: 'EIT [p/f other]',
  0x50: 'EIT [schedule]',
  0x58: 'EIT [schedule extended]',
  0x60: 'EIT [schedule other]',
  0xc3: 'SDTT',
  0xc4: 'BIT',
  0xc8: 'CDT',
};

const tableName = (tableId: number) => tableNames[tableId] ?? hex(tableId, 2);

// StreamStructureButton は、録画した TS のストリームの構成を開くボタン (#2790)。
// サービス (PMT と SDT)、ネットワーク (NIT)、ブロードキャスタ (BIT) に分けて出す。構成を記録していなければ出さない。
export function StreamStructureButton({
  structure,
}: {
  structure: StreamStructure | null | undefined;
}) {
  const { t } = useTranslation();
  const [opened, setOpened] = useState(false);
  if (structure == null) {
    return null;
  }

  return (
    <>
      <Button
        size="compact-xs"
        variant="subtle"
        onClick={() => setOpened(true)}
        w="fit-content"
        px={0}
      >
        {t('recordings.streamStructure.open')}
      </Button>
      <Modal
        opened={opened}
        onClose={() => setOpened(false)}
        title={t('recordings.streamStructure.title')}
        size={960}
      >
        <Text size="xs" c="dimmed" mb="xs">
          {t('recordings.streamStructure.description')}
        </Text>
        <Tabs defaultValue="services">
          <Tabs.List>
            <Tabs.Tab value="services" leftSection={<Tv size={16} aria-hidden />}>
              {t('recordings.streamStructure.services')}
            </Tabs.Tab>
            <Tabs.Tab value="network" leftSection={<NetworkIcon size={16} aria-hidden />}>
              {t('recordings.streamStructure.network')}
            </Tabs.Tab>
            <Tabs.Tab value="broadcaster" leftSection={<RadioTower size={16} aria-hidden />}>
              {t('recordings.streamStructure.broadcaster')}
            </Tabs.Tab>
          </Tabs.List>
          <Tabs.Panel value="services" pt="sm">
            <Services structure={structure} />
          </Tabs.Panel>
          <Tabs.Panel value="network" pt="sm">
            <Network structure={structure} />
          </Tabs.Panel>
          <Tabs.Panel value="broadcaster" pt="sm">
            <Broadcaster structure={structure} />
          </Tabs.Panel>
        </Tabs>
      </Modal>
    </>
  );
}

// Empty は、テーブルを読めなかったときの文言。
function Empty() {
  const { t } = useTranslation();

  return (
    <Text size="sm" c="dimmed">
      {t('recordings.streamStructure.empty')}
    </Text>
  );
}

// Services は、PMT の番組ごとに、PMT、PCR、ECM の PID と ES の一覧を、SDT のサービスの名前、種別、free_CA_mode と並べて出す。
// SDT に載っていて PMT のないサービス (ほかの番組の PMT を録っていないもの) も、SDT の値だけで出す。
function Services({ structure }: { structure: StreamStructure }) {
  const { t } = useTranslation();
  const numbers = [
    ...new Set([
      ...structure.programs.map((program) => program.number),
      ...structure.services.map((service) => service.serviceId),
    ]),
  ].sort((a, b) => a - b);
  if (numbers.length === 0) {
    return <Empty />;
  }

  return (
    <Stack gap="lg">
      {structure.transportStreamId != null && (
        <Text size="sm">
          {t('recordings.streamStructure.transportStreamId', {
            id: idText(structure.transportStreamId),
          })}
        </Text>
      )}
      {numbers.map((number) => {
        const program = structure.programs.find((p) => p.number === number);
        const service = structure.services.find((s) => s.serviceId === number);

        // details は、名前の下に並べる、事業者、種別、PMT、PCR、CA 記述子。どれもなければ行を出さない。
        const details = [
          service?.providerName &&
            t('recordings.streamStructure.provider', { name: service.providerName }),
          service?.serviceType != null &&
            t('recordings.streamStructure.serviceType', { type: hex(service.serviceType, 2) }),
          program && `PMT ${hex(program.pmtPid, 4)}`,
          program && `PCR ${hex(program.pcrPid, 4)}`,
          ...(program?.cas.map(
            (ca) => `CA_system_id ${hex(ca.systemId, 4)} → CA_PID ${hex(ca.pid, 4)}`,
          ) ?? []),
        ].filter(Boolean);

        return (
          <Stack key={number} gap={4}>
            <Group gap="xs">
              <Title order={5}>{service?.name || idText(number)}</Title>
              {service?.name && (
                <Text size="sm" c="dimmed" ff="monospace">
                  {idText(number)}
                </Text>
              )}
              {service?.freeCaMode && (
                <Badge size="sm" variant="light" color="gray" tt="none">
                  free_CA_mode
                </Badge>
              )}
            </Group>
            {details.length > 0 && (
              <Text size="sm" c="dimmed">
                {details.join(' / ')}
              </Text>
            )}
            {program && program.streams.length > 0 && (
              <DataTable fz="sm" verticalSpacing={4}>
                <Table.Thead>
                  <Table.Tr>
                    <Table.Th>PID</Table.Th>
                    <Table.Th>stream_type</Table.Th>
                    <Table.Th>component_tag</Table.Th>
                  </Table.Tr>
                </Table.Thead>
                <Table.Tbody>
                  {program.streams.map((stream) => (
                    <Table.Tr key={stream.pid}>
                      <Table.Td ff="monospace">{hex(stream.pid, 4)}</Table.Td>
                      <Table.Td>
                        {hex(stream.streamType, 2)}
                        {streamTypeNameOrNull(stream.streamType)}
                      </Table.Td>
                      <Table.Td ff="monospace">
                        {stream.componentTag == null ? '-' : hex(stream.componentTag, 2)}
                      </Table.Td>
                    </Table.Tr>
                  ))}
                </Table.Tbody>
              </DataTable>
            )}
          </Stack>
        );
      })}
    </Stack>
  );
}

// streamTypeNameOrNull は、名前のある stream_type なら、16 進の後に添える名前を返す。
function streamTypeNameOrNull(streamType: number) {
  const name = streamTypeName(streamType);

  return name === hex(streamType, 2) ? null : ` (${name})`;
}

// frequency は、トランスポートストリームの周波数を書く。衛星は GHz、地上は MHz にする。
function frequency(stream: NonNullable<StreamStructure['network']>['transportStreams'][number]) {
  if (stream.satelliteFrequencyKHz != null) {
    return `${(stream.satelliteFrequencyKHz / 1_000_000).toFixed(5)} GHz`;
  }
  if (stream.terrestrial != null && stream.terrestrial.frequenciesMHz.length > 0) {
    return stream.terrestrial.frequenciesMHz.map((f) => `${f.toFixed(3)} MHz`).join(', ');
  }

  return '-';
}

// Network は、NIT のネットワークと、そこに載るトランスポートストリームとサービスの一覧を出す。
function Network({ structure }: { structure: StreamStructure }) {
  const { t } = useTranslation();
  const network = structure.network;
  if (network == null) {
    return <Empty />;
  }

  return (
    <Stack gap="xs">
      <Text size="sm">
        {t('recordings.streamStructure.networkSummary', {
          name: network.name || '-',
          id: idText(network.networkId),
        })}
      </Text>
      <Table.ScrollContainer minWidth={760}>
        <DataTable fz="sm" verticalSpacing={4}>
          <Table.Thead>
            <Table.Tr>
              <Table.Th>transport_stream_id</Table.Th>
              <Table.Th>original_network_id</Table.Th>
              <Table.Th>{t('recordings.streamStructure.frequency')}</Table.Th>
              <Table.Th>{t('recordings.streamStructure.terrestrial')}</Table.Th>
              <Table.Th>{t('recordings.streamStructure.serviceIds')}</Table.Th>
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {network.transportStreams.map((stream) => (
              <Table.Tr key={`${stream.originalNetworkId}-${stream.transportStreamId}`}>
                <Table.Td ff="monospace">{hex(stream.transportStreamId, 4)}</Table.Td>
                <Table.Td ff="monospace">{hex(stream.originalNetworkId, 4)}</Table.Td>
                <Table.Td>{frequency(stream)}</Table.Td>
                <Table.Td>
                  {stream.terrestrial == null
                    ? '-'
                    : t('recordings.streamStructure.terrestrialValue', {
                        area: hex(stream.terrestrial.areaCode, 3),
                        guardInterval:
                          guardIntervals[stream.terrestrial.guardInterval] ??
                          String(stream.terrestrial.guardInterval),
                        mode:
                          transmissionModes[stream.terrestrial.transmissionMode] ??
                          String(stream.terrestrial.transmissionMode),
                      })}
                </Table.Td>
                <Table.Td ff="monospace" style={{ whiteSpace: 'normal' }}>
                  {stream.services.length === 0
                    ? '-'
                    : stream.services
                        .map((s) => `${s.serviceId} (${hex(s.serviceType, 2)})`)
                        .join(', ')}
                </Table.Td>
              </Table.Tr>
            ))}
          </Table.Tbody>
        </DataTable>
      </Table.ScrollContainer>
    </Stack>
  );
}

// SIParameters は、SI 伝送パラメータ記述子の、テーブルごとの記述 (16 進) を並べる。
function SIParameters({ parameters }: { parameters: readonly SIParameter[] }) {
  const { t } = useTranslation();
  if (parameters.length === 0) {
    return null;
  }

  return (
    <Stack gap="xs">
      {parameters.map((parameter, i) => (
        <Stack key={i} gap={4}>
          <Text size="sm" c="dimmed">
            {t('recordings.streamStructure.siParameter', {
              version: parameter.parameterVersion,
              date: parameter.updateTime,
            })}
          </Text>
          <DataTable fz="sm" verticalSpacing={4}>
            <Table.Thead>
              <Table.Tr>
                <Table.Th>table_id</Table.Th>
                <Table.Th>table_description</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {parameter.tables.map((table, j) => (
                <Table.Tr key={j}>
                  <Table.Td>
                    {tableName(table.tableId)}
                    {tableNames[table.tableId] != null && (
                      <Text span size="xs" c="dimmed" ff="monospace" ml={4}>
                        {hex(table.tableId, 2)}
                      </Text>
                    )}
                  </Table.Td>
                  <Table.Td ff="monospace" style={{ wordBreak: 'break-all' }}>
                    {table.description || '-'}
                  </Table.Td>
                </Table.Tr>
              ))}
            </Table.Tbody>
          </DataTable>
        </Stack>
      ))}
    </Stack>
  );
}

// Broadcaster は、BIT のブロードキャスタと、SI 伝送パラメータ記述子を出す。
function Broadcaster({ structure }: { structure: StreamStructure }) {
  const { t } = useTranslation();
  const bit = structure.broadcaster;
  if (bit == null) {
    return <Empty />;
  }

  return (
    <Stack gap="lg">
      <Text size="sm">
        {t('recordings.streamStructure.bitSummary', {
          id: idText(bit.originalNetworkId),
          propriety: bit.broadcastViewPropriety ? 1 : 0,
        })}
      </Text>
      <SIParameters parameters={bit.siParameters} />
      {bit.broadcasters.map((broadcaster) => (
        <Stack key={broadcaster.broadcasterId} gap={4}>
          <Group gap="xs">
            <Title order={5}>{broadcaster.name || '-'}</Title>
            <Text size="sm" c="dimmed" ff="monospace">
              broadcaster_id {broadcaster.broadcasterId}
            </Text>
          </Group>
          <SIParameters parameters={broadcaster.siParameters} />
        </Stack>
      ))}
    </Stack>
  );
}
