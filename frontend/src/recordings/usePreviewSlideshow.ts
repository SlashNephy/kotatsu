import { useReducedMotion } from '@mantine/hooks';
import { useEffect, useState } from 'react';

import {
  manifestUrl,
  previewFrame,
  slideshowFrames,
  type PreviewFrame,
  type PreviewManifest,
} from './previewFrame';

// slideCount は、スライドショーで見せるフレームの数。録画全体から等間隔に選ぶ。
const slideCount = 16;
// slideInterval は、フレームを切り替える間隔 (ミリ秒)。
const slideInterval = 1200;

// manifests は、読んだ preview.json。同じ録画に何度ホバーしても、再取得しない。プレビュー画像がなければ null。
// サーバーが一時的に応えられなかったときと、通信に失敗したときは、保持せずに、次にホバーしたときに再取得する (#1424)。
const manifests = new Map<string, Promise<PreviewManifest | null>>();

// transientStatus は、時間をおけば読めるかもしれない応答かどうか。
function transientStatus(status: number): boolean {
  return status === 408 || status === 429 || status >= 500;
}

export function loadManifest(previewUrl: string): Promise<PreviewManifest | null> {
  let manifest = manifests.get(previewUrl);
  if (manifest === undefined) {
    const forget = () => {
      manifests.delete(previewUrl);

      return null;
    };
    manifest = fetch(manifestUrl(previewUrl), { credentials: 'same-origin' }).then((response) => {
      if (response.ok) {
        // 内容が壊れていれば、読み直しても変わらないので、null を保持する。
        return (response.json() as Promise<PreviewManifest>).catch(() => null);
      }

      return transientStatus(response.status) ? forget() : null;
    }, forget);
    manifests.set(previewUrl, manifest);
  }

  return manifest;
}

// usePreviewSlideshow は、active の間、プレビュー画像のフレームを順に切り替える。いま見せるフレームを返す。
// preview.json は、初めて active になったときに読む。プレビュー画像がないか、動きを減らす設定なら、null を返し続ける。
export function usePreviewSlideshow(
  previewUrl: string | null | undefined,
  active: boolean,
): PreviewFrame | null {
  const reducedMotion = useReducedMotion();
  const [frame, setFrame] = useState<PreviewFrame | null>(null);

  const playing = active && previewUrl != null && !reducedMotion;
  // 止めたら、描く間に出していたフレームを消す (#2626)。
  if (!playing && frame !== null) {
    setFrame(null);
  }
  useEffect(() => {
    if (!active || previewUrl == null || reducedMotion) {
      return;
    }
    let cancelled = false;
    let timer = 0;
    void loadManifest(previewUrl).then((manifest) => {
      if (cancelled || manifest === null) {
        return;
      }
      const frames = slideshowFrames(manifest.times.length, slideCount);
      // フレームがなければ何も出さず、1 フレームだけなら切り替えない。
      if (frames.length <= 1) {
        setFrame(frames[0] === undefined ? null : previewFrame(manifest, frames[0]));
        return;
      }
      let step = 0;
      const show = () => {
        setFrame(previewFrame(manifest, frames[step % frames.length]!));
        step += 1;
      };
      show();
      timer = window.setInterval(show, slideInterval);
    });

    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [active, previewUrl, reducedMotion]);

  return frame;
}
