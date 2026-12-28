import { ActionIcon, Checkbox, Menu, Tooltip } from '@mantine/core';
import { Camera, PictureInPicture2 } from 'lucide-react';
import { useEffect, useState, type RefObject } from 'react';
import { useTranslation } from 'react-i18next';

import {
  captureFileName,
  captureFrame,
  captureTexts,
  copyBlob,
  overlayCanvases,
  saveBlob,
  withCaptureTexts,
} from './capture';
import { noCrop, type Crop } from './crop';
import { useCaptureFileNameTemplate } from './captureFileNameTemplate';
import { CaptureStorageFullError, uploadCapture } from '../captures/upload';
import { ControlButton, playerControlsClasses, type ShowFlash } from './PlayerControls';
import classes from './TsPlayer.module.css';
import type { useDocumentPictureInPicture } from './useDocumentPictureInPicture';
import type { PlayerMedia } from './playerMedia';

// noticeMs は、キャプチャやピクチャーインピクチャーの結果の通知を出しておく時間。
const noticeMs = 3_000;

// useNotice は、少しの間だけ出す通知。
function useNotice(): [string | null, (message: string) => void] {
  const [message, setMessage] = useState<string | null>(null);
  useEffect(() => {
    if (message === null) {
      return;
    }
    const timer = setTimeout(() => setMessage(null), noticeMs);

    return () => clearTimeout(timer);
  }, [message]);

  return [message, setMessage];
}

type CaptureOptions = {
  frameRef: RefObject<HTMLElement | null>;
  // media は、撮るときの、再生している経路を返す。映像がなければ null。
  media: () => PlayerMedia | null;
  // serviceName と programName は、キャプチャのファイル名に使う。番組が分からなければ programName は null。
  serviceName: string;
  programName: string | null;
  // captureTime は、今の場面の時刻 (Unix ミリ秒) を返す。録画では、再生位置の放送時刻を返す。
  captureTime: () => number;
  // recordingId は、録画で撮るときの録画の ID。キャプチャの一覧から、その録画を開けるようにする (#457、#908)。
  recordingId?: string | null;
  // libraryFile は、ライブラリのファイルで撮るときのファイルの ID (#2931)。一覧から、撮った場面を開けるようにする。
  libraryFile?: string | null;
  // position は、録画で撮るときの再生位置 (録画の始まりからの秒) を返す。一覧から、撮った場面を開けるようにする。
  position?: (() => number) | null;
  // caption は、今出ている字幕の文を返す (#458)。出ていなければ null。保存する画像に書き込む。
  caption?: (() => string | null) | null;
  // crop は、今の切り抜き (#496)。キャプチャも、画面と同じ範囲を切り出す。
  crop?: Crop;
  // upload は、撮った画像をサーバーのキャプチャの一覧にも送るか (#457)。端末に保存した録画の再生では送らない。
  upload?: boolean;
  // showFlash は、撮れなかったことと、サーバーに残せなかったことを、映像の上に出す。キーで撮ったときは操作バーを隠していることが
  // あり、ボタンのツールチップでは見えない。
  showFlash: ShowFlash;
};

// CaptureResult は、キャプチャの結果。映像がなければ null。
export type CaptureResult = 'saved' | 'copied' | 'failed' | null;

// Capture は、キャプチャの操作と、その設定と通知。メニュー (CaptureButton) とキー (s) で使う。
export type Capture = {
  overlays: boolean;
  setOverlays: (overlays: boolean) => void;
  // message は、コピーできたことの通知。コピーは操作バーのメニューからだけできるので、ボタンのツールチップに出す。
  message: string | null;
  capture: (action: 'save' | 'copy') => Promise<CaptureResult>;
};

// useCapture は、今の場面を画像に保存するか、コピーする操作を返す (設計書 7.5)。
export function useCapture({
  frameRef,
  media,
  serviceName,
  programName,
  captureTime,
  recordingId = null,
  libraryFile = null,
  position = null,
  caption = null,
  crop = noCrop,
  upload = true,
  showFlash,
}: CaptureOptions): Capture {
  const { t } = useTranslation();
  // overlays は、キャプチャに、字幕とコメントを含めるかどうか。
  const [overlays, setOverlays] = useState(true);
  const [template] = useCaptureFileNameTemplate();
  const [message, notify] = useNotice();

  const capture = async (action: 'save' | 'copy'): Promise<CaptureResult> => {
    const current = media();
    const frame = frameRef.current;
    if (current === null || frame === null) {
      return null;
    }
    // 画像を作る間に再生が進むので、押した時の時刻を先に取る。
    const takenAt = Date.now();
    const time = captureTime();
    const at = position?.() ?? null;
    const text = caption?.() ?? null;
    try {
      const blob = await captureFrame(current, overlays ? overlayCanvases(frame) : [], crop);
      // 番組情報を書き込んだ画像を、保存してもコピーしても、サーバーに残す (#908)。残せなくても、保存とコピーは続ける。
      const named = await withCaptureTexts(
        blob,
        captureTexts(time, serviceName, programName, text),
      );
      if (upload) {
        uploadCapture(named, {
          time,
          takenAt,
          serviceName,
          programName,
          recordingId,
          libraryFile,
          position: at,
          caption: text,
        }).catch((caught: unknown) =>
          showFlash(
            t(
              caught instanceof CaptureStorageFullError
                ? 'player.captureStorageFull'
                : 'player.captureUploadError',
            ),
            noticeMs,
          ),
        );
      }
      if (action === 'save') {
        saveBlob(named, captureFileName(time, serviceName, programName, template));

        return 'saved';
      }
      // クリップボードでは、ブラウザが文字の情報を落とすことがあるので、書き込む前の画像をコピーする。
      await copyBlob(blob);
      notify(t('player.copied'));

      return 'copied';
    } catch {
      showFlash(t('player.captureError'), noticeMs);

      return 'failed';
    }
  };

  return { overlays, setOverlays, message, capture };
}

// CaptureButton は、今の場面を画像に保存するか、コピーするメニュー (設計書 7.5)。
// 別のウィンドウに移っても開けるよう、メニューと通知はプレイヤーの中に描く。
// optional は、狭い画面で外してよいかどうか。'compact' なら、さらに狭い画面 (幅 380px 以下のプレイヤー) でだけ外す。
// 外しても、右クリック (Android では長押し) のメニューと s のキーで保存できる。
export function CaptureButton({
  capture: { overlays, setOverlays, message, capture },
  optional = false,
}: {
  capture: Capture;
  optional?: boolean | 'compact';
}) {
  const optionalClass =
    optional === 'compact'
      ? playerControlsClasses.compactOptional
      : optional
        ? playerControlsClasses.optional
        : '';
  const { t } = useTranslation();

  return (
    <Menu position="top-end" closeOnItemClick withinPortal={false}>
      <Menu.Target>
        <Tooltip
          label={message ?? t('player.capture')}
          opened={message === null ? undefined : true}
          withinPortal={false}
        >
          <ActionIcon
            variant="transparent"
            size="lg"
            aria-label={t('player.capture')}
            className={`${playerControlsClasses.button} ${optionalClass}`}
          >
            <Camera size={20} aria-hidden />
          </ActionIcon>
        </Tooltip>
      </Menu.Target>
      <Menu.Dropdown>
        <Menu.Item onClick={() => void capture('save')}>{t('player.captureSave')}</Menu.Item>
        <Menu.Item onClick={() => void capture('copy')}>{t('player.captureCopy')}</Menu.Item>
        <Menu.Divider />
        <Menu.Label>
          <Checkbox
            size="xs"
            label={t('player.captureOverlays')}
            checked={overlays}
            onChange={(event) => setOverlays(event.currentTarget.checked)}
          />
        </Menu.Label>
      </Menu.Dropdown>
    </Menu>
  );
}

// openPictureInPicture は、視聴画面を別のウィンドウに出す。
export function openPictureInPicture(
  pip: ReturnType<typeof useDocumentPictureInPicture>,
): Promise<void> {
  return pip.open(640, 360, classes.pip ?? '');
}

// PipButton は、プレイヤーを別のウィンドウに出す操作と、このページに戻す操作 (設計書 7.5)。
export function PipButton({ pip }: { pip: ReturnType<typeof useDocumentPictureInPicture> }) {
  const { t } = useTranslation();
  const [message, notify] = useNotice();
  if (!pip.supported) {
    return null;
  }

  return (
    <ControlButton
      label={pip.container === null ? t('player.pip') : t('player.pipBack')}
      icon={PictureInPicture2}
      active={pip.container !== null}
      optional
      notice={message}
      onClick={() => {
        if (pip.container === null) {
          openPictureInPicture(pip).catch(() => notify(t('player.pipError')));
        } else {
          pip.close();
        }
      }}
    />
  );
}
