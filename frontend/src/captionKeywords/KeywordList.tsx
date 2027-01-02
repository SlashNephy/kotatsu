import { Anchor, Badge, Button, Card, Group, Menu, Stack, Text } from '@mantine/core';
import { Link } from '@tanstack/react-router';
import { Captions, Pencil, Plus, Trash2 } from 'lucide-react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';

import type { ServiceOption } from '../conditions/ConditionsFields';
import {
  clearActionNotice,
  EmptyState,
  MoreMenu,
  notifyActionFailed,
  toHalfWidth,
  useConfirm,
} from '../futon';
import type { KeywordListDeleteMutation } from './__generated__/KeywordListDeleteMutation.graphql';
import { KeywordDialog, maxCaptionKeywords, type EditedKeyword } from './KeywordDialog';

// KeywordList は、自分の字幕キーワードの一覧 (設計書 6.6)。ここで登録し、編集し、削除する。語を押すと、その場面だけを出す。
// onChanged は、登録、編集、削除が済んだときに呼ぶ。
export function KeywordList({
  keywords,
  services,
  onChanged,
}: {
  keywords: readonly EditedKeyword[];
  services: readonly ServiceOption[];
  onChanged: () => void;
}) {
  const { t } = useTranslation();
  // editing は、開いているダイアログで編集している字幕キーワード。null なら新しく登録する。undefined なら開いていない。
  const [editing, setEditing] = useState<EditedKeyword | null>();
  const [remove, removing] = useMutation<KeywordListDeleteMutation>(graphql`
    mutation KeywordListDeleteMutation($id: ID!) {
      deleteCaptionKeyword(id: $id)
    }
  `);
  const { confirm, modal } = useConfirm();
  const full = keywords.length >= maxCaptionKeywords;
  const requestDelete = (keyword: EditedKeyword) =>
    confirm({
      title: t('captionKeywords.deleteTitle'),
      message: t('captionKeywords.deleteConfirm', { text: keyword.text }),
      confirmLabel: t('captionKeywords.delete'),
      onConfirm: () => {
        clearActionNotice();
        remove({
          variables: { id: keyword.id },
          onCompleted: (_response, errors) => {
            if (errors != null && errors.length > 0) {
              notifyActionFailed(t('captionKeywords.deleteError'));

              return;
            }
            onChanged();
          },
          onError: () => notifyActionFailed(t('captionKeywords.deleteError')),
        });
      },
    });

  return (
    <Stack gap="sm">
      {modal}
      {editing !== undefined && (
        <KeywordDialog
          keyword={editing}
          services={services}
          onClose={() => setEditing(undefined)}
          onSaved={onChanged}
        />
      )}
      <Group>
        {/* 上限まで登録したら、ダイアログを開けないようにする。tenban も上限を超える登録を拒む。 */}
        <Button
          leftSection={<Plus size={16} aria-hidden />}
          disabled={full}
          onClick={() => setEditing(null)}
        >
          {t('captionKeywords.create')}
        </Button>
        {full && (
          <Text size="xs" c="dimmed">
            {t('captionKeywords.limit', { count: maxCaptionKeywords })}
          </Text>
        )}
      </Group>
      {keywords.length === 0 && (
        <EmptyState
          icon={Captions}
          title={t('captionKeywords.empty')}
          hint={t('captionKeywords.emptyHint')}
        />
      )}
      {keywords.map((keyword) => (
        <Card key={keyword.id} withBorder padding="sm">
          <Group justify="space-between" wrap="nowrap">
            <Stack gap={2} miw={0} flex={1}>
              <Anchor
                fw={700}
                ff={keyword.regexp ? 'monospace' : undefined}
                style={{ overflowWrap: 'anywhere' }}
                renderRoot={(props) => (
                  <Link {...props} to="/caption-keywords" search={{ keyword: keyword.id }} />
                )}
              >
                {keyword.text}
              </Anchor>
              <Group gap={4}>
                {keyword.regexp && (
                  <Badge variant="light" color="gray" size="sm">
                    {t('rules.regexp')}
                  </Badge>
                )}
                {keyword.caseSensitive && (
                  <Badge variant="light" color="gray" size="sm">
                    {t('rules.caseSensitive')}
                  </Badge>
                )}
                <Text size="xs" c="dimmed">
                  {keyword.services.length === 0
                    ? t('captionKeywords.allServices')
                    : keyword.services.map(({ name }) => toHalfWidth(name)).join('、')}
                </Text>
              </Group>
            </Stack>
            <MoreMenu name={keyword.text} loading={removing}>
              <Menu.Item
                leftSection={<Pencil size={16} aria-hidden />}
                onClick={() => setEditing(keyword)}
              >
                {t('captionKeywords.edit')}
              </Menu.Item>
              <Menu.Item
                color="red"
                leftSection={<Trash2 size={16} aria-hidden />}
                onClick={() => requestDelete(keyword)}
              >
                {t('captionKeywords.delete')}
              </Menu.Item>
            </MoreMenu>
          </Group>
        </Card>
      ))}
    </Stack>
  );
}
