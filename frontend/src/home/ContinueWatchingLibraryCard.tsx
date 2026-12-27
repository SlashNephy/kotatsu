import { ActionIcon, AspectRatio, Box, Card, Group, Progress, Text, Tooltip } from '@mantine/core';
import { notifications } from '@mantine/notifications';
import { Link } from '@tanstack/react-router';
import { FolderOpen, X } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';

import { RecordingThumbnail } from '../recordings/RecordingThumbnail';
import { watchProgress } from '../recordings/watchProgress';
import classes from './ContinueWatchingCard.module.css';

import type { ContinueWatchingLibraryCardMutation } from './__generated__/ContinueWatchingLibraryCardMutation.graphql';

export type ContinueWatchingLibraryFileData = {
  id: string;
  fileId: string;
  library: string;
  path: string;
  name: string;
  // positionMs は、保存した再生位置 (watchPositionMs、ミリ秒)。
  positionMs: number;
  durationMs?: number | null;
  // imageUrl は、代表画像の URL のパス (thumbnailUrl)。まだ作っていなければ、読み込めずにアイコンを出す。
  imageUrl: string;
};

type Props = {
  file: ContinueWatchingLibraryFileData;
  // first は、ホームが読んだ続きから見るの数。外したファイルを、同じ引数の一覧から除く。
  first: number;
  // onRemoved は、外した後に呼ぶ。上限より後ろの分を補うよう、ホームを読み直すのに使う。
  onRemoved: () => void;
};

// ContinueWatchingLibraryCard は、続きから見るの、ライブラリのファイル (録画として登録していない TS) のカード (#2297)。
// 押すと、ライブラリの再生の画面を開き、保存した位置から再生する。録画のカード (ContinueWatchingCard) と同じく、一覧から外すボタンを重ねる。
// 外すと、ユーザーの再生位置を消すので、次は始まりから再生する。
export function ContinueWatchingLibraryCard({ file, first, onRemoved }: Props) {
  const { t } = useTranslation();
  const [commit, inFlight] = useMutation<ContinueWatchingLibraryCardMutation>(graphql`
    mutation ContinueWatchingLibraryCardMutation($fileId: String!) {
      clearLibraryWatchPosition(fileId: $fileId)
    }
  `);
  const fail = () => {
    notifications.show({ message: t('recordings.actionError'), color: 'red', role: 'alert' });
  };
  const label = t('home.removeContinueWatching', { name: file.name });
  const progress =
    file.durationMs == null ? null : watchProgress(file.positionMs, file.durationMs / 1000);

  return (
    <div className={classes.root}>
      <Card
        withBorder
        padding={0}
        h="100%"
        renderRoot={(props) => (
          <Link {...props} to="/play/library" search={{ library: file.library, path: file.path }} />
        )}
      >
        <Box pos="relative">
          <AspectRatio ratio={16 / 9}>
            <RecordingThumbnail url={file.imageUrl} />
          </AspectRatio>
          {/* どこまで見たかを、録画のカードと同じく、サムネイルの下端に細いバーで示す。長さが分からなければ出さない。 */}
          {progress !== null && (
            <Progress
              value={progress * 100}
              size={4}
              radius={0}
              color="mikan"
              aria-hidden
              pos="absolute"
              bottom={0}
              left={0}
              right={0}
              styles={{ root: { background: 'rgb(0 0 0 / 0.4)' } }}
            />
          )}
        </Box>
        <Box p="xs">
          {/* ファイルの名前は 2 行までにし、録画のカードと行の高さを揃える。 */}
          <Text size="sm" lineClamp={2} mih="2lh" style={{ overflowWrap: 'anywhere' }}>
            {file.name}
          </Text>
          <Group gap={4} mt="xs" wrap="nowrap">
            {/* 録画のカードのサービスの行の代わりに、ライブラリの名前を出す。 */}
            <FolderOpen
              size={14}
              role="img"
              aria-label={t('library.title')}
              color="var(--mantine-color-dimmed)"
            />
            <Text size="xs" c="dimmed" truncate>
              {file.library}
            </Text>
          </Group>
        </Box>
      </Card>
      <div className={classes.remove}>
        <Tooltip label={label}>
          <ActionIcon
            variant="filled"
            color="dark"
            size="sm"
            radius="xl"
            aria-label={label}
            loading={inFlight}
            onClick={() =>
              commit({
                variables: { fileId: file.fileId },
                onCompleted: (_, errors) => {
                  if (errors != null && errors.length > 0) {
                    fail();

                    return;
                  }
                  onRemoved();
                },
                onError: fail,
                updater: (store) => {
                  const root = store.getRoot();
                  const records = root.getLinkedRecords('continueWatching', { first });
                  if (records != null) {
                    root.setLinkedRecords(
                      records.filter((record) => record?.getDataID() !== file.id),
                      'continueWatching',
                      { first },
                    );
                  }
                },
              })
            }
          >
            <X size={14} aria-hidden />
          </ActionIcon>
        </Tooltip>
      </div>
    </div>
  );
}
