import { ActionIcon, Tooltip } from '@mantine/core';
import { Eye, EyeOff } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';

import { splitProgramMarks, toHalfWidth } from '../futon';
import classes from './WatchedToggle.module.css';

import type { WatchedToggleMutation } from './__generated__/WatchedToggleMutation.graphql';

// useSetWatched は、録画を視聴済みにするか、視聴済みを取り消す mutation を返す (#2183)。
// 視聴済みの記録はユーザーごとに持ち、再生位置は変えない。
export function useSetWatched() {
  return useMutation<WatchedToggleMutation>(graphql`
    mutation WatchedToggleMutation($id: ID!, $watched: Boolean!) {
      setRecordingWatched(id: $id, watched: $watched) {
        id
        watched
      }
    }
  `);
}

type Props = {
  recording: { id: string; name: string; watched: boolean };
  // onChanged は、切り替えた後の値で呼ぶ。Relay のストアを読んでいない一覧 (続きの読み込みで足した録画) を、合わせて直すのに使う。
  onChanged?: (watched: boolean) => void;
  // onError は、切り替えられなかったときに呼ぶ。
  onError: () => void;
};

// WatchedToggle は、録画の一覧のカードに重ねる、視聴済みを切り替えるボタン (#2183)。
// カードはリンクなので、ボタンはカードの中ではなく上に重ねる (ContinueWatchingCard と同じ)。
// data-watched-card を付けた、位置の基準になる要素の中に置く。
export function WatchedToggle({ recording, onChanged, onError }: Props) {
  const { t } = useTranslation();
  const [commit, inFlight] = useSetWatched();
  const label = t(recording.watched ? 'recordings.unmarkWatchedOf' : 'recordings.markWatchedOf', {
    name: toHalfWidth(splitProgramMarks(recording.name).name),
  });
  const Icon = recording.watched ? EyeOff : Eye;

  return (
    <div className={classes.root}>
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
              variables: { id: recording.id, watched: !recording.watched },
              onCompleted: (response, errors) => {
                if (errors != null && errors.length > 0) {
                  onError();

                  return;
                }
                onChanged?.(response.setRecordingWatched.watched);
              },
              onError,
            })
          }
        >
          <Icon size={14} aria-hidden />
        </ActionIcon>
      </Tooltip>
    </div>
  );
}
