import { AspectRatio, Box, Progress } from '@mantine/core';
import { useState } from 'react';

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
};

// RecordingPreviewThumbnail は、録画の 16:9 のサムネイル。マウスを乗せている間はプレビュー画像のフレームを順に見せ、
// 再生したことがあれば、どこまで見たかを下端のバーで示す。ホームと録画の一覧のカード、録画の詳細で使う。
export function RecordingPreviewThumbnail({
  thumbnailUrl,
  previewUrl,
  watchFrame,
  progress,
}: Props) {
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
      {/* 再生したことがあれば、どこまで見たかを、サムネイルの下端に細いバーで示す。 */}
      {/* 見た目の手がかりなので、読み上げない。読ませると、カードのリンクの名前に割合の数字が混ざる。 */}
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
  );
}
