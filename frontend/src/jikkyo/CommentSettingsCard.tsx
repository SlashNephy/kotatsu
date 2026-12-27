import {
  ActionIcon,
  Badge,
  Button,
  Card,
  Group,
  Select,
  Slider,
  Stack,
  Switch,
  TagsInput,
  Text,
  TextInput,
} from '@mantine/core';
import { X, MessageSquareText } from 'lucide-react';
import { CardTitle, InfoPopover, InfoSwitch, SubTitle } from '../futon';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';

import { useSaveNotice } from '../settings/saveNotice';
import { SyncedMark } from '../settings/SyncedMark';
import { usePlayerSettings, type CommentSettingsInput } from '../yunomi/usePlayerSettings';
import {
  isKeywordMuteMatch as isMatch,
  keywordMuteMatches as matches,
  maxMutedCommands,
  normalizeMutedCommands,
  type KeywordMuteMatch,
} from './comments';
import { CommentOffsetSetting } from './CommentOffsetSetting';

// fixedCommands は、固定のコメントのコマンド。suggestedCommands は、ミュートの入力の候補に出すコマンド。
const fixedCommands = ['ue', 'shita'];
const suggestedCommands = [
  'big',
  'small',
  'ue',
  'shita',
  'red',
  'pink',
  'orange',
  'yellow',
  'green',
  'cyan',
  'blue',
  'purple',
  'black',
];

// validRegExp は、正規表現として読めるかを返す。読めないものはミュートに使われないので、足す前に通知する。
const validRegExp = (pattern: string) => {
  try {
    new RegExp(pattern, 'i');

    return true;
  } catch {
    return false;
  }
};

// CommentSettingsCard は、実況のコメントの表示とミュートの設定 (#488)。ユーザーごとに持ち、端末をまたいで同期する。
export function CommentSettingsCard() {
  const { t } = useTranslation();
  const { comments, setComments } = usePlayerSettings();
  const notice = useSaveNotice();
  const [keyword, setKeyword] = useState('');
  const [match, setMatch] = useState<KeywordMuteMatch>('PARTIAL');
  const [user, setUser] = useState('');
  // スライダーは、動かしている間は手元の値を出し、離したときに保存する。保存した値が届くまでは、手元の値を出し続ける。
  // すぐに保存前の値へ戻すと、キーボードで続けて動かしたときに、戻った値から数え直して、動かした分が消える。
  const [draft, setDraft] = useState<{ opacity?: number; speed?: number; scale?: number }>({});
  // 保存した値が届いたら、描く間に、その値と同じになった手元の値を破棄する (#2626)。
  const reached = (['opacity', 'speed', 'scale'] as const).filter((key) => {
    const value = draft[key];

    return value !== undefined && Math.abs(value - comments[key]) < 1e-9;
  });
  if (reached.length > 0) {
    setDraft((d) => {
      const next = { ...d };
      for (const key of reached) {
        delete next[key];
      }

      return next;
    });
  }

  const current = (): CommentSettingsInput => ({
    opacity: comments.opacity,
    speed: comments.speed,
    scale: comments.scale,
    showAll: comments.showAll,
    mutedKeywords: comments.mutedKeywords.flatMap((k) =>
      isMatch(k.match) ? [{ text: k.text, match: k.match }] : [],
    ),
    mutedUsers: [...comments.mutedUsers],
    mutedCommands: [...comments.mutedCommands],
    mixOtherBroadcasts: comments.mixOtherBroadcasts,
  });
  // save は、変えた設定を保存し、結果を設定の保存の通知で伝える (#1740)。失敗したら、スライダーを保存してある値に戻す。
  const save = (change: Partial<CommentSettingsInput>) => {
    setComments(
      { ...current(), ...change },
      {
        onSaved: notice.saved,
        onFailed: (error) => {
          notice.failed(error);
          setDraft({});
        },
      },
    );
  };

  const keywordText = keyword.trim();
  const keywordInvalid = match === 'REGEX' && keywordText !== '' && !validRegExp(keywordText);
  const addKeyword = () => {
    if (keywordText === '' || keywordInvalid) {
      return;
    }
    save({ mutedKeywords: [...current().mutedKeywords, { text: keywordText, match }] });
    setKeyword('');
  };
  const userText = user.trim();
  const addUser = () => {
    if (userText === '' || comments.mutedUsers.includes(userText)) {
      return;
    }
    save({ mutedUsers: [...comments.mutedUsers, userText] });
    setUser('');
  };

  const slider = (
    key: 'opacity' | 'speed' | 'scale',
    min: number,
    max: number,
    format: (value: number) => string,
  ) => (
    <Stack gap={4}>
      <Group justify="space-between">
        <Text size="sm">{t(`settings.comments.${key}`)}</Text>
        <Text size="sm" c="dimmed">
          {format(draft[key] ?? comments[key])}
        </Text>
      </Group>
      <Slider
        aria-label={t(`settings.comments.${key}`)}
        min={min}
        max={max}
        step={0.05}
        value={draft[key] ?? comments[key]}
        label={null}
        onChange={(value) => setDraft((d) => ({ ...d, [key]: value }))}
        onChangeEnd={(value) => {
          const rounded = Math.round(value * 100) / 100;
          setDraft((d) => ({ ...d, [key]: rounded }));
          save({ [key]: rounded });
        }}
      />
    </Stack>
  );

  return (
    <Card withBorder>
      <Stack gap="sm">
        {/* コメントの設定はアカウントに保存する。この端末だけの設定と同じ画面に並ぶので、同期のアイコンを付ける (#2571)。 */}
        <Group gap={6}>
          <CardTitle icon={MessageSquareText}>{t('settings.comments.title')}</CardTitle>
          <SyncedMark />
        </Group>
        {slider('opacity', 0.1, 1, (v) => `${Math.round(v * 100)}%`)}
        {slider('speed', 0.5, 2, (v) => `×${v.toFixed(2)}`)}
        {slider('scale', 0.5, 1.5, (v) => `×${v.toFixed(2)}`)}
        <CommentOffsetSetting onSaved={notice.saved} />
        <InfoSwitch
          name={t('settings.comments.showAll')}
          info={t('settings.comments.showAllHelp')}
          checked={comments.showAll}
          onChange={(event) => save({ showAll: event.currentTarget.checked })}
        />

        <InfoSwitch
          name={t('settings.comments.mixOtherBroadcasts')}
          info={t('settings.comments.mixOtherBroadcastsHelp')}
          checked={comments.mixOtherBroadcasts}
          onChange={(event) => save({ mixOtherBroadcasts: event.currentTarget.checked })}
        />

        <Stack gap={4}>
          <SubTitle>{t('settings.comments.mutedKeywords')}</SubTitle>
          <Group gap="xs" align="flex-start" wrap="nowrap">
            <TextInput
              aria-label={t('settings.comments.keyword')}
              placeholder={t('settings.comments.keyword')}
              value={keyword}
              maxLength={100}
              error={keywordInvalid ? t('settings.comments.invalidRegex') : undefined}
              onChange={(event) => setKeyword(event.currentTarget.value)}
              onKeyDown={(event) => {
                if (event.key === 'Enter' && !event.nativeEvent.isComposing) {
                  addKeyword();
                }
              }}
              flex={1}
            />
            <Select
              aria-label={t('settings.comments.match')}
              data={matches.map((value) => ({
                value,
                label: t(`settings.comments.matches.${value}`),
              }))}
              value={match}
              allowDeselect={false}
              onChange={(value) => value !== null && isMatch(value) && setMatch(value)}
              w={140}
            />
            <Button
              variant="default"
              onClick={addKeyword}
              disabled={keywordText === '' || keywordInvalid}
            >
              {t('settings.comments.add')}
            </Button>
          </Group>
          <Group gap={6}>
            {comments.mutedKeywords.map((k, i) => (
              <Badge
                key={`${k.match}:${k.text}:${i}`}
                variant="light"
                color="gray"
                tt="none"
                rightSection={
                  <ActionIcon
                    size="xs"
                    variant="transparent"
                    color="gray"
                    aria-label={t('settings.comments.remove', { name: k.text })}
                    onClick={() =>
                      save({ mutedKeywords: current().mutedKeywords.filter((_, j) => j !== i) })
                    }
                  >
                    <X size={12} />
                  </ActionIcon>
                }
              >
                {k.text}
                <Text span size="xs" c="dimmed">
                  {' '}
                  ({isMatch(k.match) ? t(`settings.comments.matches.${k.match}`) : k.match})
                </Text>
              </Badge>
            ))}
          </Group>
        </Stack>

        <Stack gap={4}>
          <Group gap={4} wrap="nowrap">
            <SubTitle>{t('settings.comments.mutedCommands')}</SubTitle>
            <InfoPopover name={t('settings.comments.mutedCommands')}>
              {t('settings.comments.mutedCommandsHelp')}
            </InfoPopover>
          </Group>
          <Switch
            label={t('settings.comments.muteFixed')}
            checked={fixedCommands.every((command) => comments.mutedCommands.includes(command))}
            onChange={(event) => {
              const others = comments.mutedCommands.filter(
                (command) => !fixedCommands.includes(command),
              );
              save({
                mutedCommands: normalizeMutedCommands(
                  event.currentTarget.checked ? [...others, ...fixedCommands] : others,
                ),
              });
            }}
          />
          <TagsInput
            aria-label={t('settings.comments.mutedCommands')}
            placeholder={t('settings.comments.mutedCommandsPlaceholder')}
            data={suggestedCommands}
            value={[...comments.mutedCommands]}
            maxTags={maxMutedCommands}
            splitChars={[' ', ',']}
            onChange={(value) => save({ mutedCommands: normalizeMutedCommands(value) })}
          />
        </Stack>

        <Stack gap={4}>
          <Group gap={4} wrap="nowrap">
            <SubTitle>{t('settings.comments.mutedUsers')}</SubTitle>
            <InfoPopover name={t('settings.comments.mutedUsers')}>
              {t('settings.comments.mutedUsersHelp')}
            </InfoPopover>
          </Group>
          <Group gap="xs" wrap="nowrap">
            <TextInput
              aria-label={t('settings.comments.userId')}
              placeholder={t('settings.comments.userId')}
              value={user}
              maxLength={64}
              onChange={(event) => setUser(event.currentTarget.value)}
              onKeyDown={(event) => {
                if (event.key === 'Enter' && !event.nativeEvent.isComposing) {
                  addUser();
                }
              }}
              flex={1}
            />
            <Button
              variant="default"
              onClick={addUser}
              disabled={userText === '' || comments.mutedUsers.includes(userText)}
            >
              {t('settings.comments.add')}
            </Button>
          </Group>
          <Group gap={6}>
            {comments.mutedUsers.map((id) => (
              <Badge
                key={id}
                variant="light"
                color="gray"
                tt="none"
                ff="monospace"
                rightSection={
                  <ActionIcon
                    size="xs"
                    variant="transparent"
                    color="gray"
                    aria-label={t('settings.comments.remove', { name: id })}
                    onClick={() =>
                      save({ mutedUsers: comments.mutedUsers.filter((u) => u !== id) })
                    }
                  >
                    <X size={12} />
                  </ActionIcon>
                }
              >
                {id}
              </Badge>
            ))}
          </Group>
        </Stack>
      </Stack>
    </Card>
  );
}
