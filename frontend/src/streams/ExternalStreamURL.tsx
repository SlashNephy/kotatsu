import { Alert, Button, CopyButton, Group, Stack, Text, TextInput } from '@mantine/core';
import { Check, Copy, ExternalLink } from 'lucide-react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';

import type { ExternalStreamURLMutation } from './__generated__/ExternalStreamURLMutation.graphql';
import { zonedFormat } from '../futon';

const timeFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

type Props = {
  // target は、URL を発行するサービス (ライブ視聴) か録画の ID。
  target: string;
  // live は、ライブ視聴の URL かどうか。ライブは、開いている間チューナーを使うことを添える。
  live?: boolean;
};

// useExternalStreamURL は、VLC や mpv で開く、署名付きの映像の URL を発行する (設計書 7.6)。
// 発行のボタンを置く場所 (録画の詳細の「再生」のメニューなど) と、発行した URL を出す場所を分けられるよう、状態だけを持つ。
// shown は、発行の結果 (URL か失敗) を出すダイアログを開いているかどうか。閉じても結果は消さず、閉じる間も中身を出しておく。
export function useExternalStreamURL(target: string) {
  const [create, creating] = useMutation<ExternalStreamURLMutation>(graphql`
    mutation ExternalStreamURLMutation($target: ID!) {
      createStreamURL(target: $target) {
        url
        expiresAt
      }
    }
  `);
  const [issued, setIssued] = useState<IssuedStreamURL | null>(null);
  const [error, setError] = useState(false);
  const [shown, setShown] = useState(false);
  const issue = () => {
    setError(false);
    create({
      variables: { target },
      onCompleted: (response, errors) => {
        if (errors != null && errors.length > 0) {
          setError(true);
          setShown(true);

          return;
        }
        setIssued({
          url: new URL(response.createStreamURL.url, window.location.origin).href,
          expiresAt: response.createStreamURL.expiresAt,
        });
        setShown(true);
      },
      onError: () => {
        setError(true);
        setShown(true);
      },
    });
  };

  return { issue, creating, issued, error, shown, hide: () => setShown(false) };
}

type IssuedStreamURL = { url: string; expiresAt: string };

type ResultProps = {
  issued: IssuedStreamURL | null;
  error: boolean;
  // live は、ライブ視聴の URL かどうか。ライブは、開いている間チューナーを使うことを添える。
  live?: boolean;
};

// ExternalStreamURLResult は、発行した URL と期限、コピーのボタンを出す。発行に失敗したら、そのことを出す。
export function ExternalStreamURLResult({ issued, error, live = false }: ResultProps) {
  const { t } = useTranslation();
  if (!error && issued === null) {
    return null;
  }

  return (
    <Stack gap={4}>
      {error && (
        <Alert color="red" role="alert">
          {t('streamURL.error')}
        </Alert>
      )}
      {issued !== null && (
        <>
          <Text size="xs" c="dimmed">
            {t(live ? 'streamURL.descriptionLive' : 'streamURL.description', {
              until: timeFormat.format(Date.parse(issued.expiresAt)),
            })}
          </Text>
          <Group gap="xs" wrap="nowrap">
            <TextInput
              value={issued.url}
              readOnly
              style={{ flex: 1 }}
              size="xs"
              aria-label={t('streamURL.label')}
            />
            <CopyButton value={issued.url}>
              {({ copied, copy }) => (
                <Button
                  size="xs"
                  variant="default"
                  leftSection={
                    copied ? <Check size={14} aria-hidden /> : <Copy size={14} aria-hidden />
                  }
                  onClick={copy}
                >
                  {copied ? t('streamURL.copied') : t('streamURL.copy')}
                </Button>
              )}
            </CopyButton>
          </Group>
        </>
      )}
    </Stack>
  );
}

// ExternalStreamURL は、URL を発行するボタンと、発行した URL を並べて出す (設計書 7.6)。
export function ExternalStreamURL({ target, live = false }: Props) {
  const { t } = useTranslation();
  const { issue, creating, issued, error } = useExternalStreamURL(target);

  return (
    <Stack gap={4}>
      <Group>
        <Button
          variant="default"
          leftSection={<ExternalLink size={16} aria-hidden />}
          onClick={issue}
          loading={creating}
        >
          {t('streamURL.issue')}
        </Button>
      </Group>
      <ExternalStreamURLResult issued={issued} error={error} live={live} />
    </Stack>
  );
}
