import { ActionIcon, Anchor, Group, Loader, Menu, Progress, Stack, Text } from '@mantine/core';
import { Link } from '@tanstack/react-router';
import { Captions, EllipsisVertical } from 'lucide-react';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

import { progressPercent, remainingLabel } from '../admin/jobs';
import { zonedFormat } from '../futon';

// AutoCaptionsState は、録画の字幕の自動生成の状態 (#1682、設計書 6.1)。
export type AutoCaptionsState =
  | 'NOT_GENERATED'
  | 'QUEUED'
  | 'RUNNING'
  | 'GENERATED'
  | 'FAILED'
  | 'NOT_CONFIGURED';

export type AutoCaptionsValue = {
  readonly state: AutoCaptionsState | '%future added value';
  readonly generatedAt: string | null | undefined;
  // model は、最後に生成したときに使ったモデルのファイルの名前。
  readonly model: string | null | undefined;
  // count は、最後に生成した字幕の数。
  readonly count: number;
  readonly progress:
    | { readonly ratio: number; readonly remainingSeconds: number | null | undefined }
    | null
    | undefined;
};

// captionModelsAnchor は、録画の既定値の画面 (/admin/recording) の、字幕の自動生成のモデルの欄の id。
// 「置かれていない」の案内から、その欄へ飛ぶのに使う。
export const captionModelsAnchor = 'caption-models';

const generatedAtFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// autoCaptionsActive は、生成を待っているか、生成しているかを返す。この間は、CM の区間の見分けと同じく、読み直し続ける。
export function autoCaptionsActive(state: AutoCaptionsValue['state']): boolean {
  return state === 'QUEUED' || state === 'RUNNING';
}

// AutoCaptionsStatus は、録画の字幕の自動生成の状態を出す (#1682)。モデルがなくて取りやめたときは、管理者には、
// モデルを置く画面へのリンク (settingsLink) を添える。管理者でなければ、settingsLink を渡さない。
// hint が false なら、生成した字幕の見方の説明を出さない。
export function AutoCaptionsStatus({
  status,
  settingsLink,
  hint = true,
}: {
  status: AutoCaptionsValue;
  settingsLink?: ReactNode;
  hint?: boolean;
}) {
  const { t } = useTranslation();
  const generatedAt =
    status.generatedAt == null ? null : generatedAtFormat.format(Date.parse(status.generatedAt));

  return (
    <Stack gap={4} role="status">
      {status.state === 'QUEUED' && (
        <Group gap={6}>
          <Loader size={12} aria-hidden />
          <Text size="sm">{t('recordings.autoCaptions.queued')}</Text>
        </Group>
      )}
      {status.state === 'RUNNING' && (
        <>
          <Group gap={6}>
            <Loader size={12} aria-hidden />
            <Text size="sm">{t('recordings.autoCaptions.running')}</Text>
          </Group>
          {status.progress != null && (
            <>
              <Progress
                value={progressPercent(status.progress.ratio)}
                size="sm"
                aria-label={t('recordings.autoCaptions.running')}
              />
              <Text size="xs" c="dimmed">
                {`${progressPercent(status.progress.ratio)}% ・ ${remainingLabel(t, status.progress.remainingSeconds)}`}
              </Text>
            </>
          )}
        </>
      )}
      {status.state === 'GENERATED' && (
        <Text size="sm">
          {status.count > 0
            ? t('recordings.autoCaptions.generated', { count: status.count })
            : t('recordings.autoCaptions.none')}
        </Text>
      )}
      {status.state === 'FAILED' && (
        <Text size="sm" c="red">
          {t('recordings.autoCaptions.failed')}
        </Text>
      )}
      {status.state === 'NOT_CONFIGURED' && (
        <>
          <Text size="sm" c="amber">
            {t('recordings.autoCaptions.notConfigured')}
          </Text>
          {settingsLink}
        </>
      )}
      {(status.state === 'NOT_GENERATED' || status.state === '%future added value') && (
        <Text size="sm" c="dimmed">
          {t('recordings.autoCaptions.notGenerated')}
        </Text>
      )}
      {/* 生成し直している間と、生成し直しに失敗した後は、前に生成した字幕を使っていると添える。 */}
      {generatedAt !== null &&
        (status.state === 'GENERATED' ? (
          <Text size="xs" c="dimmed">
            {t('recordings.autoCaptions.generatedAt', {
              at: generatedAt,
              model: status.model ?? '',
            })}
          </Text>
        ) : (
          <Text size="xs" c="dimmed">
            {t('recordings.autoCaptions.previous', { at: generatedAt, count: status.count })}
          </Text>
        ))}
      {hint && status.count > 0 && (
        <Text size="xs" c="dimmed">
          {t('recordings.autoCaptions.hint')}
        </Text>
      )}
    </Stack>
  );
}

// CaptionModelsLink は、字幕の自動生成のモデルを置く画面へのリンク。モデルを置けるのは管理者だけなので、管理者にだけ出す。
export function CaptionModelsLink() {
  const { t } = useTranslation();

  return (
    <Anchor component={Link} to="/admin/recording" hash={captionModelsAnchor} size="sm">
      {t('recordings.autoCaptions.notConfiguredLink')}
    </Anchor>
  );
}

// AutoCaptionsControl は、再生の画面で出す、字幕の自動生成の状態と、生成を頼む操作 (#2835)。
export type AutoCaptionsControl = {
  status: AutoCaptionsValue;
  settingsLink?: ReactNode;
  // onGenerate は、生成を頼む。頼めない利用者 (視聴者ロール) では null。
  onGenerate: (() => void) | null;
  // requesting は、生成を頼んで返事を待っている間。
  requesting: boolean;
  // failed は、生成を頼めなかったか。
  failed: boolean;
};

// AutoCaptionsMenuItem は、三点のメニューに足す、字幕の自動生成の項目。生成したことがあれば、生成し直す項目にする。
// 待っている間と生成している間は、押せない項目にして、その様子を出す。
export function AutoCaptionsMenuItem({ control }: { control: AutoCaptionsControl }) {
  const { t } = useTranslation();
  const { status, onGenerate, requesting } = control;
  if (onGenerate === null) {
    return null;
  }
  const label =
    status.state === 'QUEUED'
      ? t('recordings.autoCaptions.queued')
      : status.state === 'RUNNING'
        ? t('recordings.autoCaptions.running')
        : status.generatedAt == null
          ? t('recordings.autoCaptions.generate')
          : t('recordings.autoCaptions.regenerate');

  return (
    <Menu.Item
      leftSection={<Captions size={14} aria-hidden />}
      disabled={requesting || autoCaptionsActive(status.state)}
      onClick={onGenerate}
    >
      {label}
    </Menu.Item>
  );
}

// AutoCaptionsHeader は、再生の画面の字幕の履歴の先頭に出す、自動生成の字幕の状態 (#2835)。生成は、見出しの横の三点のメニューから頼む。
// 視聴者ロールのユーザーと、待っている間と生成している間は、メニューを出さない。
export function AutoCaptionsHeader({ control }: { control: AutoCaptionsControl }) {
  const { t } = useTranslation();
  const { status, settingsLink, onGenerate } = control;

  return (
    <Stack gap={4}>
      <Group justify="space-between" gap="xs" wrap="nowrap" mih={22}>
        <Text size="sm" fw={700}>
          {t('recordings.autoCaptions.title')}
        </Text>
        {onGenerate !== null && !autoCaptionsActive(status.state) && (
          <Menu position="bottom-end" withinPortal>
            <Menu.Target>
              <ActionIcon
                variant="subtle"
                color="gray"
                size="sm"
                aria-label={t('recordings.autoCaptions.moreActions')}
              >
                <EllipsisVertical size={16} aria-hidden />
              </ActionIcon>
            </Menu.Target>
            <Menu.Dropdown>
              <AutoCaptionsMenuItem control={control} />
            </Menu.Dropdown>
          </Menu>
        )}
      </Group>
      <AutoCaptionsStatus status={status} settingsLink={settingsLink} hint={false} />
    </Stack>
  );
}
