import { Card, Group, Select, Stack, Switch } from '@mantine/core';
import { createFileRoute, Link } from '@tanstack/react-router';
import { Suspense, useState } from 'react';
import { useTranslation } from 'react-i18next';

import {
  ErrorBoundary,
  InfoField,
  InfoSwitch,
  PageLoader,
  useDocumentTitle,
  PageBreadcrumbs,
  PageTitle,
} from '../../futon';
import { CommentSettingsCard } from '../../jikkyo/CommentSettingsCard';
import { AutoSaveTextInput } from '../../settings/AutoSaveFields';
import { useSaveNotice } from '../../settings/saveNotice';
import { ShortcutKeysCard } from '../../settings/ShortcutKeysCard';
import { useDeviceSave } from '../../settings/useAutoSave';
import { WatchPositionsClear } from '../../settings/WatchPositionsClear';
import {
  autoPictureInPictureSupported,
  useAutoPictureInPicture,
} from '../../yunomi/autoPictureInPicture';
import { fullscreenLandscapeSupported, useFullscreenLandscape } from '../../yunomi/landscapeLock';
import { touchSupported, useSwipeControlsSetting } from '../../yunomi/swipeControls';
import { captureFileName, captureFileNameItems, captureFileNameMacros } from '../../yunomi/capture';
import { autoPlayNextSeconds, useAutoPlayNext } from '../../yunomi/autoPlayNext';
import { useCmAutoSkip } from '../../yunomi/cmAutoSkip';
import { useFieldRate } from '../../yunomi/fieldRate';
import {
  interpolationRates,
  useInterpolation,
  useInterpolationRate,
} from '../../yunomi/frameInterpolation';
import { useCaptureFileNameTemplate } from '../../yunomi/captureFileNameTemplate';
import { DataBroadcastStorageReset } from '../../yunomi/DataBroadcastStorageReset';
import { DeviceBenchmark } from '../../yunomi/DeviceBenchmark';
import { DataBroadcastZipcodeInput } from '../../yunomi/DataBroadcastZipcodeInput';
import { SyncedMark } from '../../settings/SyncedMark';
import { useDataBroadcastPreload } from '../../yunomi/dataBroadcastPreload';
import { useLowLatency } from '../../yunomi/liveCatchUp';
import { usePlayerSettings } from '../../yunomi/usePlayerSettings';
import { useMiniPlayer } from '../../yunomi/miniPlayer';
import { superResolutionMethods, superResolutionStrengths } from '../../yunomi/pictureUpscaler';
import {
  useSuperResolution,
  useSuperResolutionMethod,
  useSuperResolutionStrength,
} from '../../yunomi/superResolution';
import { useVideoDecoder, videoDecoders } from '../../yunomi/videoDecoder';
import { useHDRDisplay, useHDROutput } from '../../yunomi/hdr';
import { useMuteOtherTabs } from '../../yunomi/exclusiveAudio';
import { hdrOutputSupported } from '../../yunomi/hdrDrawing';
import { LoadErrorAlert } from '../../relay/LoadErrorAlert';

// captionBackgrounds は、字幕の背景の選択肢 (#491)。broadcast は放送の指定どおり、ほかは黒の不透明度。
const captionBackgrounds = ['broadcast', '0', '0.25', '0.5', '0.75', '1'];

// captureExampleTime は、キャプチャのファイル名の例に使う時刻。ファイル名は端末のローカル時刻で書くので、ローカル時刻で作る。
const captureExampleTime = new Date(2026, 9, 16, 21, 0, 5).getTime();

export const Route = createFileRoute('/settings/player')({
  staticData: { narrow: true, settingsNav: true },
  component: PlayerSettingsPage,
});

// PlayerSettingsPage は、プレイヤーと実況のコメントの設定 (設計書 10.3、#980)。
function PlayerSettingsPage() {
  const { t } = useTranslation();
  useDocumentTitle([t('settings.pages.player.title')]);

  return (
    <Stack gap="md">
      {/* 広い画面では左の設定の一覧で移れるので、パンくずは隠す。 */}
      <PageBreadcrumbs
        hiddenFrom="md"
        items={[
          { label: t('nav.settings'), renderRoot: (props) => <Link {...props} to="/settings" /> },
          { label: t('settings.pages.player.title') },
        ]}
      />
      <PageTitle>{t('settings.pages.player.title')}</PageTitle>
      <ErrorBoundary fallback={(error, retry) => <LoadErrorAlert error={error} retry={retry} />}>
        <Suspense fallback={<PageLoader />}>
          <PlayerSettings />
        </Suspense>
      </ErrorBoundary>
    </Stack>
  );
}

function PlayerSettings() {
  const { t } = useTranslation();
  const player = usePlayerSettings();
  const [dataBroadcastPreload, setDataBroadcastPreload] = useDataBroadcastPreload();
  const [captureTemplate, setCaptureTemplate] = useCaptureFileNameTemplate();
  const [lowLatency, setLowLatency] = useLowLatency();
  const [cmAutoSkip, setCmAutoSkip] = useCmAutoSkip();
  const [autoPlayNext, setAutoPlayNext] = useAutoPlayNext();
  const [fieldRate, setFieldRate] = useFieldRate();
  const [interpolation, setInterpolation] = useInterpolation();
  const [interpolationRate, setInterpolationRate] = useInterpolationRate();
  const [superResolution, setSuperResolution] = useSuperResolution();
  const [superResolutionStrength, setSuperResolutionStrength] = useSuperResolutionStrength();
  const [superResolutionMethod, setSuperResolutionMethod] = useSuperResolutionMethod();
  const [hdrOutput, setHDROutput] = useHDROutput();
  const [muteOtherTabs, setMuteOtherTabs] = useMuteOtherTabs();
  const [videoDecoder, setVideoDecoder] = useVideoDecoder();
  // 擬似 HDR (#1656) は、WebGL の HDR の出力を持つブラウザでしか描けないので、持たなければ切り替えさせない。
  const [hdrOutputAvailable] = useState(hdrOutputSupported);
  const hdrDisplay = useHDRDisplay();
  const [autoPictureInPicture, setAutoPictureInPicture] = useAutoPictureInPicture();
  const [miniPlayer, setMiniPlayer] = useMiniPlayer();
  // 自動で別のウィンドウに出せないブラウザでは、設定の項目を出さない (#492)。
  const [autoPictureInPictureAvailable] = useState(autoPictureInPictureSupported);
  const [fullscreenLandscape, setFullscreenLandscape] = useFullscreenLandscape();
  // 画面の向きを固定できないブラウザでは、設定の項目を出さない (#1599)。
  const [fullscreenLandscapeAvailable] = useState(fullscreenLandscapeSupported);
  const [swipeControls, setSwipeControls] = useSwipeControlsSetting();
  // タッチで操作できない端末では、スワイプの設定の項目を出さない (#1598)。
  const [swipeControlsAvailable] = useState(touchSupported);
  // 変えたら、保存の通知を出す (#1740)。この端末の設定は deviceSave で、アカウントの設定は saveCallbacks で通知する。
  // 通知はこの画面で出し、プレイヤーと共有するフックの中では出さない。
  const deviceSave = useDeviceSave();
  const notice = useSaveNotice();
  const saveCallbacks = { onSaved: notice.saved, onFailed: notice.failed };

  return (
    <Stack gap="md">
      <Card withBorder>
        <Stack gap="xs">
          {/* 管理者がオプトインしたソースごとに、ユーザーもオプトインする (#1405、設計書 7.4)。 */}
          {player.availableCommentSources.map((source) => (
            <Switch
              key={source}
              label={
                <Group gap={6} component="span">
                  {t(`settings.account.commentSource.${source}`)}
                  <SyncedMark />
                </Group>
              }
              checked={player.commentSources.includes(source)}
              onChange={(event) =>
                player.setCommentSources(
                  event.currentTarget.checked
                    ? [...player.commentSources, source]
                    : player.commentSources.filter((enabled) => enabled !== source),
                  saveCallbacks,
                )
              }
            />
          ))}
          <Switch
            label={
              <Group gap={6} component="span">
                {t('settings.account.captions')}
                <SyncedMark />
              </Group>
            }
            checked={player.captionsEnabled}
            onChange={(event) =>
              player.setCaptionsEnabled(event.currentTarget.checked, saveCallbacks)
            }
          />
          {/* 字幕の見た目と、文字スーパーを出すかどうか (#491)。字幕を出さなければ、どれも効かない。 */}
          <Stack gap="xs" pl="lg">
            <Switch
              size="sm"
              label={t('settings.account.superimposeLive')}
              disabled={!player.captionsEnabled}
              checked={player.captions.superimposeLive}
              onChange={(event) =>
                player.setCaptions(
                  { ...player.captions, superimposeLive: event.currentTarget.checked },
                  saveCallbacks,
                )
              }
            />
            <Switch
              size="sm"
              label={t('settings.account.superimposeRecorded')}
              disabled={!player.captionsEnabled}
              checked={player.captions.superimposeRecorded}
              onChange={(event) =>
                player.setCaptions(
                  { ...player.captions, superimposeRecorded: event.currentTarget.checked },
                  saveCallbacks,
                )
              }
            />
            <Switch
              size="sm"
              label={t('settings.account.captionStroke')}
              disabled={!player.captionsEnabled}
              checked={player.captions.stroke}
              onChange={(event) =>
                player.setCaptions(
                  { ...player.captions, stroke: event.currentTarget.checked },
                  saveCallbacks,
                )
              }
            />
            <Select
              size="xs"
              label={t('settings.account.captionBackground')}
              disabled={!player.captionsEnabled}
              allowDeselect={false}
              data={captionBackgrounds.map((value) => ({
                value,
                label:
                  value === 'broadcast'
                    ? t('settings.account.captionBackgroundBroadcast')
                    : `${Math.round(Number(value) * 100)}%`,
              }))}
              value={
                player.captions.backgroundOpacity === null
                  ? 'broadcast'
                  : String(player.captions.backgroundOpacity)
              }
              onChange={(value) =>
                value !== null &&
                player.setCaptions(
                  {
                    ...player.captions,
                    backgroundOpacity: value === 'broadcast' ? null : Number(value),
                  },
                  saveCallbacks,
                )
              }
            />
          </Stack>
          <InfoSwitch
            name={t('settings.account.dataBroadcastPreload')}
            info={t('settings.account.dataBroadcastPreloadHelp')}
            checked={dataBroadcastPreload}
            onChange={(event) => deviceSave(setDataBroadcastPreload)(event.currentTarget.checked)}
          />
          <InfoSwitch
            name={t('settings.account.lowLatency')}
            info={t('settings.account.lowLatencyHelp')}
            checked={lowLatency}
            onChange={(event) => deviceSave(setLowLatency)(event.currentTarget.checked)}
          />
          <InfoSwitch
            name={t('settings.account.cmAutoSkip')}
            mark={<SyncedMark />}
            info={t('settings.account.cmAutoSkipHelp')}
            checked={cmAutoSkip}
            onChange={(event) => deviceSave(setCmAutoSkip)(event.currentTarget.checked)}
          />
          <InfoSwitch
            name={t('settings.account.autoPlayNext')}
            mark={<SyncedMark />}
            info={t('settings.account.autoPlayNextHelp', { seconds: autoPlayNextSeconds })}
            checked={autoPlayNext}
            onChange={(event) => deviceSave(setAutoPlayNext)(event.currentTarget.checked)}
          />
          {/* 表示が追いつくかは端末によるので、端末ごとに保存する (#1655)。 */}
          <InfoSwitch
            name={t('settings.account.fieldRate')}
            info={t('settings.account.fieldRateHelp')}
            checked={fieldRate}
            onChange={(event) => deviceSave(setFieldRate)(event.currentTarget.checked)}
          />
          {/* 乱れずに間に合うかは端末とブラウザによるので、端末ごとに保存する。 */}
          <InfoField
            name={t('settings.account.videoDecoder')}
            info={t('settings.account.videoDecoderHelp', { quality: t('player.decoded') })}
          >
            {(id) => (
              <Select
                id={id}
                aria-label={t('settings.account.videoDecoder')}
                allowDeselect={false}
                data={videoDecoders.map((name) => ({
                  value: name,
                  label: t(`settings.account.videoDecoders.${name}`),
                }))}
                value={videoDecoder}
                onChange={(value) => {
                  const name = videoDecoders.find((candidate) => candidate === value);
                  if (name !== undefined) {
                    deviceSave(setVideoDecoder)(name);
                  }
                }}
              />
            )}
          </InfoField>
          {/* GPU の負荷と、拡大する大きさは端末の画面によるので、端末ごとに保存する (#1654)。 */}
          <InfoSwitch
            name={t('settings.account.superResolution')}
            info={t('settings.account.superResolutionHelp')}
            checked={superResolution}
            onChange={(event) => deviceSave(setSuperResolution)(event.currentTarget.checked)}
          />
          {/* 拡大の方式。Anime4K は細部が増えるが GPU の負荷が大きいので、端末の GPU に合わせて選ばせる (#1653)。 */}
          <InfoField
            name={t('settings.account.superResolutionMethod')}
            info={t('settings.account.superResolutionMethodHelp')}
          >
            {(id) => (
              <Select
                id={id}
                aria-label={t('settings.account.superResolutionMethod')}
                disabled={!superResolution}
                allowDeselect={false}
                data={superResolutionMethods.map((method) => ({
                  value: method,
                  label: t(`settings.account.superResolutionMethods.${method}`),
                }))}
                value={superResolutionMethod}
                onChange={(value) => {
                  const method = superResolutionMethods.find((m) => m === value);
                  if (method !== undefined) {
                    deviceSave(setSuperResolutionMethod)(method);
                  }
                }}
              />
            )}
          </InfoField>
          {/* 鮮鋭化の強さ。映像の質と画面によって好みが分かれるので、RTX Video Super Resolution の品質の段階のように選ばせる (#1654)。 */}
          <InfoField
            name={t('settings.account.superResolutionStrength')}
            info={t('settings.account.superResolutionStrengthHelp')}
          >
            {(id) => (
              <Select
                id={id}
                aria-label={t('settings.account.superResolutionStrength')}
                disabled={!superResolution}
                allowDeselect={false}
                data={superResolutionStrengths.map((strength) => ({
                  value: String(strength),
                  label: t(`settings.account.superResolutionStrengths.${strength}`),
                }))}
                value={String(superResolutionStrength)}
                onChange={(value) => {
                  const strength = superResolutionStrengths.find((s) => String(s) === value);
                  if (strength !== undefined) {
                    deviceSave(setSuperResolutionStrength)(strength);
                  }
                }}
              />
            )}
          </InfoField>
          {/* 画面が HDR を出せるかは端末によるので、端末ごとに保存する (#1656)。 */}
          {hdrOutputAvailable && hdrDisplay ? (
            <InfoSwitch
              name={t('settings.account.hdrOutput')}
              info={t('settings.account.hdrOutputHelp')}
              checked={hdrOutput}
              onChange={(event) => deviceSave(setHDROutput)(event.currentTarget.checked)}
            />
          ) : (
            // 使えない理由と、入れても変わらない理由は、押さなくても読めるように出しておく。
            <Switch
              label={t('settings.account.hdrOutput')}
              description={
                hdrOutputAvailable
                  ? t('settings.account.hdrOutputNoDisplay')
                  : t('settings.account.hdrOutputUnsupported')
              }
              disabled={!hdrOutputAvailable}
              checked={hdrOutputAvailable && hdrOutput}
              onChange={(event) => deviceSave(setHDROutput)(event.currentTarget.checked)}
            />
          )}
          {/* GPU の負荷と、作ったフレームの崩れ方は端末と映像によるので、端末ごとに保存する (#1655)。 */}
          <InfoSwitch
            name={t('settings.account.interpolation')}
            info={t('settings.account.interpolationHelp')}
            checked={interpolation}
            onChange={(event) => deviceSave(setInterpolation)(event.currentTarget.checked)}
          />
          {/* ブラウザは画面の書き換えの速さを教えないので、既定は、書き換えの間隔を計測して合わせる (#1655)。 */}
          <Stack gap="xs" pl="lg">
            <InfoField
              size="xs"
              name={t('settings.account.interpolationRate')}
              info={t('settings.account.interpolationRateHelp')}
            >
              {(id) => (
                <Select
                  id={id}
                  aria-label={t('settings.account.interpolationRate')}
                  size="xs"
                  disabled={!interpolation}
                  allowDeselect={false}
                  data={interpolationRates.map((rate) => ({
                    value: rate === null ? 'display' : String(rate),
                    label:
                      rate === null
                        ? t('settings.account.interpolationRateDisplay')
                        : t('settings.account.interpolationRateFps', { rate }),
                  }))}
                  value={interpolationRate === null ? 'display' : String(interpolationRate)}
                  onChange={(value) =>
                    value !== null &&
                    deviceSave(setInterpolationRate)(
                      interpolationRates.find((rate) => String(rate) === value) ?? null,
                    )
                  }
                />
              )}
            </InfoField>
          </Stack>
          <InfoField
            name={t('settings.account.captureFileName')}
            mark={<SyncedMark />}
            info={t('settings.account.captureFileNameHelp', {
              items: captureFileNameItems.join(' '),
              macros: captureFileNameMacros.join(' '),
              example: captureFileName(
                captureExampleTime,
                'NHK総合1・東京',
                'ニュース７🈑',
                captureTemplate,
              ),
            })}
          >
            {(id) => (
              <AutoSaveTextInput
                id={id}
                placeholder={t('settings.account.captureFileNameDefault')}
                trim={false}
                value={captureTemplate}
                onSave={(template) => {
                  deviceSave(setCaptureTemplate)(template);

                  return Promise.resolve(true);
                }}
              />
            )}
          </InfoField>
          <DataBroadcastZipcodeInput />
          <DataBroadcastStorageReset />
          <InfoSwitch
            name={t('settings.account.miniPlayer')}
            mark={<SyncedMark />}
            info={t('settings.account.miniPlayerHelp')}
            checked={miniPlayer}
            onChange={(event) => deviceSave(setMiniPlayer)(event.currentTarget.checked)}
          />
          {/* 同じ端末のタブどうしの話なので、端末ごとに保存する (#2924)。 */}
          <InfoSwitch
            name={t('settings.account.muteOtherTabs')}
            info={t('settings.account.muteOtherTabsHelp')}
            checked={muteOtherTabs}
            onChange={(event) => deviceSave(setMuteOtherTabs)(event.currentTarget.checked)}
          />
          {autoPictureInPictureAvailable && (
            <InfoSwitch
              name={t('settings.account.autoPictureInPicture')}
              mark={<SyncedMark />}
              info={t('settings.account.autoPictureInPictureHelp')}
              checked={autoPictureInPicture}
              onChange={(event) => deviceSave(setAutoPictureInPicture)(event.currentTarget.checked)}
            />
          )}
          {fullscreenLandscapeAvailable && (
            <InfoSwitch
              name={t('settings.account.fullscreenLandscape')}
              info={t('settings.account.fullscreenLandscapeHelp')}
              checked={fullscreenLandscape}
              onChange={(event) => deviceSave(setFullscreenLandscape)(event.currentTarget.checked)}
            />
          )}
          {swipeControlsAvailable && (
            <InfoSwitch
              name={t('settings.account.swipeControls')}
              mark={<SyncedMark />}
              info={t('settings.account.swipeControlsHelp')}
              checked={swipeControls}
              onChange={(event) => deviceSave(setSwipeControls)(event.currentTarget.checked)}
            />
          )}
        </Stack>
      </Card>

      {/* 補間やフィールドごとの表示を入れてよいかを、この端末で試す (#1771)。 */}
      <DeviceBenchmark />

      <ShortcutKeysCard />

      {player.jikkyoAvailable && <CommentSettingsCard />}

      <WatchPositionsClear />
    </Stack>
  );
}
