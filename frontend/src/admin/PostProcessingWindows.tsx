import { Group, Stack, Switch, Text, TextInput } from '@mantine/core';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';

import { InfoPopover, SubTitle } from '../futon';

// PostProcessingKind は、時間帯を決められる後処理の種類 (#2613)。
export type PostProcessingKind = 'TRANSCODE' | 'CM_DETECT' | 'AUTO_CAPTIONS';

// PostProcessingWindow は、後処理のジョブを始めてよい時間帯。時刻は HH:MM。
export type PostProcessingWindow = {
  readonly kind: string;
  readonly start: string;
  readonly end: string;
};

// PostProcessingWindowChange は、時間帯の変更。start と end が null なら、時間帯を外す。
export type PostProcessingWindowChange = {
  kind: PostProcessingKind;
  start: string | null;
  end: string | null;
};

const kinds: PostProcessingKind[] = ['TRANSCODE', 'CM_DETECT', 'AUTO_CAPTIONS'];

const kindKeys = {
  TRANSCODE: 'admin.settings.postProcessingWindow.kind.TRANSCODE',
  CM_DETECT: 'admin.settings.postProcessingWindow.kind.CM_DETECT',
  AUTO_CAPTIONS: 'admin.settings.postProcessingWindow.kind.AUTO_CAPTIONS',
} as const;

// defaultWindow は、時間帯を決め始めたときの初めの時間帯。夜間に回す使い方が多いと見込む。
const defaultWindow = { start: '01:00', end: '06:00' };

type Props = {
  windows: readonly PostProcessingWindow[];
  onSave: (change: PostProcessingWindowChange) => Promise<boolean>;
};

// PostProcessingWindows は、後処理のジョブを始めてよい時間帯を、種類ごとに決める (設計書 6.1、#2613)。
// 決めない種類は、いつでも始める。時間帯の外では、待っているジョブを始めず、動いているジョブは止めない。
export function PostProcessingWindows({ windows, onSave }: Props) {
  const { t } = useTranslation();

  return (
    <Stack gap="xs">
      <Group gap={4} wrap="nowrap">
        <SubTitle>{t('admin.settings.postProcessingWindow.title')}</SubTitle>
        <InfoPopover name={t('admin.settings.postProcessingWindow.title')}>
          {t('admin.settings.postProcessingWindow.help')}
        </InfoPopover>
      </Group>
      {kinds.map((kind) => {
        const window = windows.find((candidate) => candidate.kind === kind) ?? null;

        return (
          <WindowRow
            // 保存した時間帯が変わったら、欄の下書きを破棄して作り直す。
            key={`${kind}:${window?.start ?? ''}-${window?.end ?? ''}`}
            kind={kind}
            window={window}
            onSave={onSave}
          />
        );
      })}
    </Stack>
  );
}

// WindowRow は、1 つの種類の時間帯。切り替えで決めるかを選び、決めるなら始まりと終わりの時刻を入れる。
// 時刻は、2 つの欄の外へ移ったときに、始まりと終わりが同じでなければ保存する。空にした欄は、保存してある時刻に戻す。
function WindowRow({
  kind,
  window,
  onSave,
}: {
  kind: PostProcessingKind;
  window: PostProcessingWindow | null;
  onSave: (change: PostProcessingWindowChange) => Promise<boolean>;
}) {
  const { t } = useTranslation();
  const label = t(kindKeys[kind]);
  const [start, setStart] = useState(window?.start ?? '');
  const [end, setEnd] = useState(window?.end ?? '');
  const same = start !== '' && start === end;
  const saveTimes = () => {
    if (window === null) {
      return;
    }
    const next = { start: start || window.start, end: end || window.end };
    setStart(next.start);
    setEnd(next.end);
    if (next.start !== next.end && (next.start !== window.start || next.end !== window.end)) {
      void onSave({ kind, ...next });
    }
  };

  return (
    <Group gap="sm" align="flex-start" justify="space-between" wrap="wrap">
      <Switch
        size="sm"
        label={t('admin.settings.postProcessingWindow.enable', { kind: label })}
        checked={window !== null}
        onChange={(event) =>
          void onSave(
            event.currentTarget.checked
              ? { kind, ...defaultWindow }
              : { kind, start: null, end: null },
          )
        }
      />
      {window !== null && (
        <Group
          gap="xs"
          align="flex-start"
          // 始まりから終わりへ移る間は保存しない。保存すると読み直した値で欄を作り直し、打っている途中の終わりを失うため。
          // 2 つの欄の外へフォーカスが出たときに、まとめて保存する。
          onBlur={(event) => {
            if (!(
              event.relatedTarget instanceof Node &&
              event.currentTarget.contains(event.relatedTarget)
            )) {
              saveTimes();
            }
          }}
        >
          <TextInput
            type="time"
            size="xs"
            w={110}
            aria-label={t('admin.settings.postProcessingWindow.start', { kind: label })}
            value={start}
            onChange={(event) => setStart(event.currentTarget.value)}
          />
          <Text size="sm" mt={4} aria-hidden>
            〜
          </Text>
          <TextInput
            type="time"
            size="xs"
            w={110}
            aria-label={t('admin.settings.postProcessingWindow.end', { kind: label })}
            value={end}
            onChange={(event) => setEnd(event.currentTarget.value)}
            error={same ? t('admin.settings.postProcessingWindow.same') : undefined}
          />
        </Group>
      )}
    </Group>
  );
}
