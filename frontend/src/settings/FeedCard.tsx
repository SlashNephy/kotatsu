import { Alert, Button, Card, Code, CopyButton, Group, Stack, Text } from '@mantine/core';
import { Check, Copy, Plus, RefreshCw, Ban, type LucideIcon } from 'lucide-react';
import { useTranslation } from 'react-i18next';

import { zonedFormat, CardTitle, useConfirm } from '../futon';

const dateTimeFormat = zonedFormat({
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

export type FeedItem = {
  createdAt: string;
  lastUsedAt: string | null | undefined;
};

export type IssuedUrl = {
  // label は、URL が何のためのものかの見出し。URL が 1 つなら省く。
  label?: string;
  url: string;
};

type Props = {
  icon: LucideIcon;
  title: string;
  description: string;
  // issuedMessage は、発行した直後に URL と一緒に出す説明。
  issuedMessage: string;
  emptyMessage: string;
  createLabel: string;
  // feed は、発行した URL の記録。発行していなければ null。
  feed: FeedItem | null | undefined;
  // issued は、発行した直後にだけ分かる URL。出していなければ null。
  issued: IssuedUrl[] | null;
  // disabledMessage は、管理者が発行を無効にしているときに出す説明 (#1755)。渡すと、発行のボタンを出さず、取り消しだけを許す。
  disabledMessage?: string | undefined;
  onCloseIssued: () => void;
  onCreate: () => void;
  onRevoke: () => void;
};

// FeedCard は、Cookie を送れないアプリに配信する URL (設計書 9.8) の発行、発行し直し、取り消しのカード。
// 予約の iCalendar (#1255) と、ライブ視聴の M3U と番組表の XMLTV (#1324) で使う。URL は、発行した直後にだけ出す。
export function FeedCard({
  icon,
  title,
  description,
  issuedMessage,
  emptyMessage,
  createLabel,
  feed,
  issued,
  disabledMessage,
  onCloseIssued,
  onCreate,
  onRevoke,
}: Props) {
  const { t } = useTranslation();
  const { confirm, modal } = useConfirm();

  return (
    <Card withBorder>
      {modal}
      <Stack gap="xs">
        <CardTitle icon={icon}>{title}</CardTitle>
        <Text size="sm" c="dimmed">
          {description}
        </Text>
        {issued !== null && (
          <Alert color="teal" role="status" withCloseButton onClose={onCloseIssued}>
            <Stack gap={4}>
              <Text size="sm">{issuedMessage}</Text>
              {issued.map(({ label, url }) => (
                <Stack key={url} gap={2}>
                  {label !== undefined && (
                    <Text size="xs" fw={700}>
                      {label}
                    </Text>
                  )}
                  <Group gap="xs" wrap="nowrap">
                    <Code miw={0} style={{ overflowWrap: 'anywhere' }}>
                      {url}
                    </Code>
                    <CopyButton value={url}>
                      {({ copied, copy }) => (
                        <Button
                          size="compact-sm"
                          variant="default"
                          flex="none"
                          leftSection={
                            copied ? (
                              <Check size={14} aria-hidden />
                            ) : (
                              <Copy size={14} aria-hidden />
                            )
                          }
                          onClick={copy}
                        >
                          {copied ? t('settings.account.copied') : t('settings.account.copy')}
                        </Button>
                      )}
                    </CopyButton>
                  </Group>
                </Stack>
              ))}
            </Stack>
          </Alert>
        )}
        {disabledMessage !== undefined && (
          <Alert color="gray" role="status">
            {disabledMessage}
          </Alert>
        )}
        {feed == null ? (
          <Text size="sm" c="dimmed">
            {emptyMessage}
          </Text>
        ) : (
          <Text size="xs" c="dimmed">
            {t('settings.account.apiTokenTimes', {
              created: dateTimeFormat.format(Date.parse(feed.createdAt)),
              lastUsed:
                feed.lastUsedAt == null ? '-' : dateTimeFormat.format(Date.parse(feed.lastUsedAt)),
            })}
          </Text>
        )}
        <Group gap="xs">
          {disabledMessage === undefined && (
            <Button
              leftSection={
                feed == null ? <Plus size={12} aria-hidden /> : <RefreshCw size={12} aria-hidden />
              }
              size="compact-sm"
              onClick={onCreate}
            >
              {feed == null ? createLabel : t('settings.account.recreateFeed')}
            </Button>
          )}
          {feed != null && (
            <Button
              leftSection={<Ban size={12} aria-hidden />}
              size="compact-sm"
              variant="default"
              color="red"
              onClick={() =>
                confirm({
                  title: t('settings.account.revokeFeedTitle'),
                  message: t('settings.account.revokeFeedConfirm', { name: title }),
                  confirmLabel: t('settings.account.revokeFeed'),
                  onConfirm: onRevoke,
                })
              }
            >
              {t('settings.account.revokeFeed')}
            </Button>
          )}
        </Group>
      </Stack>
    </Card>
  );
}
