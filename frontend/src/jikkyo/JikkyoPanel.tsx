import { Box, Button, Group, Text, TextInput, VisuallyHidden } from '@mantine/core';
import { Send } from 'lucide-react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';

import type { SessionStatus } from './session';

type Props = {
  channelName: string;
  status: SessionStatus | null;
  onPost: (text: string) => Promise<void>;
};

// maxLength は、投稿できるコメントの長さの上限。ニコニコ実況と同じにする。
const maxLength = 75;

// JikkyoPanel は、実況のコメントを投稿する欄 (設計書 7.4)。つながり具合と勢いは JikkyoStatusBar に出す。
export function JikkyoPanel({ channelName, status, onPost }: Props) {
  const { t } = useTranslation();
  const [text, setText] = useState('');
  const [posting, setPosting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const connected = status?.kind === 'connected';

  const submit = async () => {
    const value = text.trim();
    if (value === '' || posting) {
      return;
    }
    setPosting(true);
    setError(null);
    try {
      await onPost(value);
      // 待つ間に次のコメントを打っていたら、消さずに残す。
      setText((current) => (current.trim() === value ? '' : current));
    } catch {
      setError(t('jikkyo.postError'));
    } finally {
      setPosting(false);
    }
  };

  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        void submit();
      }}
    >
      <Group gap="xs" wrap="nowrap" align="flex-start">
        <TextInput
          style={{ flex: 1 }}
          size="sm"
          aria-label={t('jikkyo.comment')}
          placeholder={t('jikkyo.placeholder', { channel: channelName })}
          maxLength={maxLength}
          value={text}
          disabled={!connected}
          error={error}
          onChange={(event) => {
            setText(event.currentTarget.value);
            setError(null);
          }}
        />
        <Button
          type="submit"
          size="sm"
          loading={posting}
          disabled={!connected || text.trim() === ''}
          leftSection={<Send size={16} aria-hidden />}
        >
          {t('jikkyo.post')}
        </Button>
      </Group>
    </form>
  );
}

type StatusBarProps = {
  // channelId は、つないでいる実況のチャンネル (jk4 など)。
  channelId: string;
  status: SessionStatus | null;
  // force は、実況の勢い (1 分あたりのコメントの数。#490)。まだ数えていなければ null。
  force: number | null;
};

// statusBarHeight は、JikkyoStatusBar の高さ。状態が変わっても高さを変えず、下の一覧と投稿の欄を動かさない。
export const statusBarHeight = 28;

// JikkyoStatusBar は、実況のコメントの一覧の上に置く行。左につないでいるチャンネルとつながり具合を、右に勢いを出す。
export function JikkyoStatusBar({ channelId, status, force }: StatusBarProps) {
  const { t } = useTranslation();
  const connected = status?.kind === 'connected';
  const color = connected
    ? 'var(--mantine-color-success)'
    : status?.kind === 'disconnected'
      ? 'var(--mantine-color-red-6)'
      : 'var(--mantine-color-gray-5)';

  return (
    <Group h={statusBarHeight} px="xs" gap="xs" justify="space-between" wrap="nowrap">
      <Group gap={6} wrap="nowrap" style={{ minWidth: 0 }} role="status">
        <Box
          w={8}
          h={8}
          style={{ borderRadius: '50%', backgroundColor: color, flexShrink: 0 }}
          aria-hidden
        />
        <Text size="xs" fw={700} style={{ flexShrink: 0 }}>
          {t('jikkyo.status.channel', { channel: channelId })}
        </Text>
        {/* 接続できているのは当たり前なので、画面には出さず、読み上げにだけ残す。 */}
        {connected ? (
          <VisuallyHidden>{t('jikkyo.status.connected')}</VisuallyHidden>
        ) : (
          <Text size="xs" c="dimmed" truncate>
            {status?.kind === 'disconnected'
              ? t('jikkyo.status.disconnected', { seconds: status.retryIn })
              : t('jikkyo.status.connecting')}
          </Text>
        )}
      </Group>
      {connected && force !== null && (
        <Text size="xs" c="dimmed" title={t('jikkyo.forceHelp')} style={{ flexShrink: 0 }}>
          {t('jikkyo.force', { count: force })}
        </Text>
      )}
    </Group>
  );
}
