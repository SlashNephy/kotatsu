import { Group, Table, Text } from '@mantine/core';
import { useTranslation } from 'react-i18next';

import { DataTable, InfoPopover, zonedFormat } from '../futon';
import type { AnimeImportSource } from '../routes/admin/__generated__/integrationsQuery.graphql';

const importedAtFormat = zonedFormat({
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// importSourceKeys は、取り込み元の名前の翻訳のキー。
const importSourceKeys = {
  SAYA_DEFINITIONS: 'admin.settings.animeSourceSaya',
  ARM: 'admin.settings.animeSourceArm',
  SYOBOCAL_TITLES: 'admin.settings.animeSourceSyobocalTitles',
  ANNICT_WORKS: 'admin.settings.animeSourceAnnictWorks',
} as const satisfies Partial<Record<AnimeImportSource, string>>;

type AnimeImportItem = {
  source: AnimeImportSource;
  checkedAt: string;
  importedAt: string | null | undefined;
  itemCount: number;
  error: string | null | undefined;
};

// AnimeImports は、連携先の情報ごとに、取り込んだ件数と最後に取り込んだ日時を並べる。
// 失敗と未取り込みだけ、行の右端に状態を出す。失敗の理由は、info のアイコンを押すと出す。
export function AnimeImports({ imports }: { imports: readonly AnimeImportItem[] }) {
  const { t } = useTranslation();

  return (
    <DataTable>
      <Table.Thead>
        <Table.Tr>
          <Table.Th>{t('admin.settings.animeImportSource')}</Table.Th>
          <Table.Th ta="right" visibleFrom="xs">
            {t('admin.settings.animeImportCount')}
          </Table.Th>
          <Table.Th visibleFrom="xs">{t('admin.settings.animeImportedAt')}</Table.Th>
          <Table.Th aria-label={t('admin.settings.animeImportState')} />
        </Table.Tr>
      </Table.Thead>
      <Table.Tbody>
        {imports.map((item) => {
          const name =
            item.source in importSourceKeys
              ? t(importSourceKeys[item.source as keyof typeof importSourceKeys])
              : item.source;
          const imported =
            item.importedAt == null
              ? null
              : {
                  items: item.itemCount.toLocaleString('ja-JP'),
                  at: importedAtFormat.format(Date.parse(item.importedAt)),
                };

          return (
            <Table.Tr key={item.source}>
              <Table.Td>
                {name}
                {/* 狭い画面では、件数と日時のカラムを隠し、名前の下に出す。 */}
                {imported !== null && (
                  <Text size="xs" c="dimmed" hiddenFrom="xs">
                    {t('admin.settings.animeImported', imported)}
                  </Text>
                )}
              </Table.Td>
              <Table.Td ta="right" visibleFrom="xs" style={{ whiteSpace: 'nowrap' }}>
                {imported?.items ?? '-'}
              </Table.Td>
              <Table.Td visibleFrom="xs" style={{ whiteSpace: 'nowrap' }}>
                {imported?.at ?? '-'}
              </Table.Td>
              <Table.Td>
                {item.error != null ? (
                  <Group gap={4} justify="flex-end" wrap="nowrap">
                    <Text size="sm" fw={700} c="red">
                      {t('admin.settings.animeImportFailed')}
                    </Text>
                    <InfoPopover name={t('admin.settings.animeImportFailure', { name })}>
                      {t('admin.settings.animeImportFailedReason', {
                        at: importedAtFormat.format(Date.parse(item.checkedAt)),
                        error: item.error,
                      })}
                    </InfoPopover>
                  </Group>
                ) : (
                  imported === null && (
                    <Text size="sm" c="dimmed" ta="right" style={{ whiteSpace: 'nowrap' }}>
                      {t('admin.settings.animeNeverImported')}
                    </Text>
                  )
                )}
              </Table.Td>
            </Table.Tr>
          );
        })}
      </Table.Tbody>
    </DataTable>
  );
}
