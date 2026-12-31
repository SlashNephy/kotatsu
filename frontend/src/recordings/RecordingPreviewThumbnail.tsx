import { AspectRatio, Box, Group, Progress, Text } from '@mantine/core';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';

import { RecordingDot } from './RecordingStateBadge';
import { RecordingThumbnail } from './RecordingThumbnail';
import { framePosition, type FramePosition } from './previewFrame';
import { usePreviewSlideshow } from './usePreviewSlideshow';

type Props = {
  // thumbnailUrl は、録画の代表画像。
  thumbnailUrl: string | null | undefined;
  // previewUrl は、シークバー用のプレビュー画像。マウスを乗せている間、そのフレームを順に見せる。
  previewUrl: string | null | undefined;
  // watchFrame は、前回見た位置に合うプレビュー画像のフレーム。渡せば、マウスを乗せていない間、代表画像の代わりに出す。
  watchFrame?: (FramePosition & { url: string }) | null;
  // progress は、どこまで見たかの割合 (0〜1)。見ていなければ null。
  progress: number | null;
  // recording は、録画中かどうか。録画中なら、左下に録画中と重ね、下端のバーは progress を録った割合として赤で示す。
  recording?: boolean;
};

// RecordingPreviewThumbnail は、録画の 16:9 のサムネイル。マウスを乗せている間はプレビュー画像のフレームを順に見せ、
// 再生したことがあれば、どこまで見たかを下端のバーで示す。ホームと録画の一覧のカード、録画の詳細で使う。
// 録画中と渡されれば、左下に録画中と重ね、下端のバーで録った割合を示す。
export function RecordingPreviewThumbnail({
  thumbnailUrl,
  previewUrl,
  watchFrame,
  progress,
  recording = false,
}: Props) {
  const { t } = useTranslation();
  const [hovered, setHovered] = useState(false);
  const slide = usePreviewSlideshow(previewUrl, hovered);
  // マウスを乗せている間はフレームを順に見せ、そうでなければ、前回見た位置のフレームを見せる。
  const overlay =
    slide !== null && previewUrl != null
      ? { url: previewUrl, frame: slide }
      : watchFrame != null
        ? { url: watchFrame.url, frame: framePosition(watchFrame) }
        : null;

  return (
    <Box
      pos="relative"
      onPointerEnter={(event) => setHovered(event.pointerType === 'mouse')}
      onPointerLeave={() => setHovered(false)}
    >
      <AspectRatio ratio={16 / 9}>
        <RecordingThumbnail url={thumbnailUrl} />
      </AspectRatio>
      {/* プレビュー画像のフレームは、代表画像の上に重ねて見せる。 */}
      {overlay !== null && (
        <Box
          aria-hidden
          pos="absolute"
          inset={0}
          style={{
            backgroundImage: `url(${JSON.stringify(overlay.url)})`,
            backgroundRepeat: 'no-repeat',
            backgroundSize: overlay.frame.backgroundSize,
            backgroundPosition: overlay.frame.backgroundPosition,
          }}
        />
      )}
      {recording && (
        <Group
          gap={6}
          pos="absolute"
          bottom={8}
          left={6}
          px="xs"
          py={2}
          wrap="nowrap"
          style={{ background: 'rgb(0 0 0 / 0.6)', borderRadius: 'var(--mantine-radius-xl)' }}
        >
          <RecordingDot />
          <Text size="xs" fw={700} c="white">
            {t('recordings.state.RECORDING')}
          </Text>
        </Group>
      )}
      {/* 再生したことがあれば、どこまで見たかを、サムネイルの下端に細いバーで示す。録画中は録った割合を示す。 */}
      {/* 見た目の手がかりなので、読み上げない。読ませると、カードのリンクの名前に割合の数字が混ざる。 */}
      {progress !== null && (
        <Progress
          value={progress * 100}
          size={4}
          radius={0}
          color={recording ? 'red' : 'mikan'}
          aria-hidden
          pos="absolute"
          bottom={0}
          left={0}
          right={0}
          styles={{ root: { background: 'rgb(0 0 0 / 0.4)' } }}
        />
      )}
    </Box>
  );
}
