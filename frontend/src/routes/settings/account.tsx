import {
  Menu,
  Alert,
  Anchor,
  Button,
  Card,
  Checkbox,
  Group,
  Stack,
  Switch,
  Text,
} from '@mantine/core';
import { SlidersHorizontal, Clapperboard, Unlink } from 'lucide-react';
import { createFileRoute, Link } from '@tanstack/react-router';
import { Suspense, startTransition, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useRelayEnvironment } from 'react-relay';

import {
  animeRecordCallbackError,
  destinationNames,
  type AnimeRecordDestinationName,
} from '../../animeRecords/destinations';
import { useRecordOnDevice } from '../../animeRecords/recordOnDevice';
import { useDataChanges } from '../../changes/DataChanges';
import { DramaRecords, FirstDramaRecords } from '../../drama/DramaRecords';
import {
  ErrorBoundary,
  PageLoader,
  StartLoading,
  useDocumentTitle,
  zonedFormat,
  PageBreadcrumbs,
  CardTitle,
  MoreMenu,
  useConfirm,
  SubTitle,
  PageTitle,
} from '../../futon';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';
import { AutoSaveNumberInput } from '../../settings/AutoSaveFields';
import { useSaveNotice } from '../../settings/saveNotice';
import { useAutoSave, useDeviceSave } from '../../settings/useAutoSave';
import { mutate } from '../../settings/mutate';
import type { accountBeginMutation } from './__generated__/accountBeginMutation.graphql';
import type { accountDisconnectMutation } from './__generated__/accountDisconnectMutation.graphql';
import type { accountQuery } from './__generated__/accountQuery.graphql';
import type {
  AnimeRecordSettingsInput,
  accountSettingsMutation,
} from './__generated__/accountSettingsMutation.graphql';
import { LoadErrorAlert } from '../../relay/LoadErrorAlert';

type AccountSearch = {
  // connected は、記録先と連携して戻ってきたときの記録先 (#927)。simkl は、見たドラマの記録先 (#1649)。
  connected?: AnimeRecordDestinationName | 'simkl';
  // error は、記録先との連携に失敗して戻ってきたときの理由。
  error?: string;
};

export const Route = createFileRoute('/settings/account')({
  staticData: { narrow: true, settingsNav: true },
  validateSearch: (search: Record<string, unknown>): AccountSearch => {
    const result: AccountSearch = {};
    if (
      search['connected'] === 'annict' ||
      search['connected'] === 'anilist' ||
      search['connected'] === 'simkl'
    ) {
      result.connected = search['connected'];
    }
    if (typeof search['error'] === 'string') {
      result.error = search['error'];
    }

    return result;
  },
  component: AccountPage,
});

const connectedAtFormat = zonedFormat({
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// AccountPage は、外部のサービスのアカウントとの連携の画面 (#927、設計書 10.3)。見たアニメを、Annict と AniList に記録し、
// 見たドラマを Simkl に記録する (#1649)。管理者がそれぞれの連携を無効にしているときは、設定を出さない。
function AccountPage() {
  const { t } = useTranslation();
  useDocumentTitle([t('settings.pages.account.title')]);

  return (
    <Stack gap="md">
      {/* 広い画面では左の設定の一覧で移れるので、パンくずは隠す。 */}
      <PageBreadcrumbs
        hiddenFrom="md"
        items={[
          { label: t('nav.settings'), renderRoot: (props) => <Link {...props} to="/settings" /> },
          { label: t('settings.pages.account.title') },
        ]}
      />
      <PageTitle>{t('settings.pages.account.title')}</PageTitle>
      {/* スピナーを 2 つ並べないよう、アニメとドラマをまとめて待つ。 */}
      <Suspense fallback={<PageLoader />}>
        <StartLoading>
          <FirstDramaRecords />
        </StartLoading>
        <ErrorBoundary fallback={(error, retry) => <LoadErrorAlert error={error} retry={retry} />}>
          <AnimeRecords />
        </ErrorBoundary>
        {/* ドラマの記録 (#1649) を読めなくても、アニメの記録の設定は出し続ける。 */}
        <ErrorBoundary fallback={(error, retry) => <LoadErrorAlert error={error} retry={retry} />}>
          <DramaRecordsSection />
        </ErrorBoundary>
      </Suspense>
    </Stack>
  );
}

// DramaRecordsSection は、Simkl との連携を出す (#1649)。Simkl から戻ってきたときの結果は、こちらで出す。
function DramaRecordsSection() {
  const search = Route.useSearch();
  const navigate = Route.useNavigate();

  return (
    <DramaRecords
      connected={search.connected === 'simkl'}
      error={search.error}
      onDismiss={() => void navigate({ search: {}, replace: true })}
    />
  );
}

const query = graphql`
  query accountQuery {
    animeRecordSettings {
      enabled
      thresholdPercent
      watchingOnFirst
      watchingOnEpisode
      watchedOnLast
      notifyWishlist
      destinations {
        destination
        available
        connection {
          accountName
          connectedAt
        }
      }
    }
  }
`;

function AnimeRecords() {
  const { t } = useTranslation();
  const { confirm, modal } = useConfirm();
  const environment = useRelayEnvironment();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  // fetchKey を変えると、読み直す。連携を外した後や、設定を保存した後に使う。
  const [fetchKey, setFetchKey] = useState(0);
  // ほかの端末で連携や設定を変えたら、読み直す (#503)。
  const viewerChanges = useDataChanges(['VIEWER_SETTINGS']);
  const data = useLazyLoadQuery<accountQuery>(
    query,
    {},
    { fetchKey: `${fetchKey}:${viewerChanges}`, fetchPolicy: 'store-and-network' },
  );
  const settings = data.animeRecordSettings;
  const [running, setRunning] = useState(false);
  const notice = useSaveNotice();
  const { save: autoSave } = useAutoSave();
  const refresh = () => startTransition(() => setFetchKey((key) => key + 1));
  // 戻ってきたときの結果は、一度出したら URL から外す。読み直したときに、もう一度出さないため。
  const clearSearch = () => void navigate({ search: {}, replace: true });
  // run は、記録先との連携と、連携を外す操作を動かし、成功したかを返す。失敗したら、設定の保存と同じ通知で理由を出す (#1740)。
  const run = (operation: () => Promise<void>): Promise<boolean> => {
    setRunning(true);

    return operation()
      .then(() => true)
      .catch((caught: unknown) => {
        notice.failed(caught);

        return false;
      })
      .finally(() => setRunning(false));
  };

  if (!settings.enabled) {
    return <Alert color="gray">{t('animeRecords.disabled')}</Alert>;
  }

  const connect = (destination: AnimeRecordDestinationName) =>
    run(async () => {
      const response = await mutate<accountBeginMutation>(
        environment,
        graphql`
          mutation accountBeginMutation($destination: AnimeRecordDestination!) {
            beginAnimeRecordConnection(destination: $destination)
          }
        `,
        { destination: destination === 'annict' ? 'ANNICT' : 'ANILIST' },
      );
      window.location.assign(response.beginAnimeRecordConnection);
    });
  const disconnect = (destination: AnimeRecordDestinationName) =>
    run(async () => {
      await mutate<accountDisconnectMutation>(
        environment,
        graphql`
          mutation accountDisconnectMutation($destination: AnimeRecordDestination!) {
            disconnectAnimeRecord(destination: $destination) {
              enabled
            }
          }
        `,
        { destination: destination === 'annict' ? 'ANNICT' : 'ANILIST' },
      );
      clearSearch();
      refresh();
    });
  // save は、記録の設定を保存する (#1740)。結果は、設定の保存の通知で伝える。
  const save = (input: () => AnimeRecordSettingsInput) =>
    autoSave(async () => {
      await mutate<accountSettingsMutation>(
        environment,
        graphql`
          mutation accountSettingsMutation($input: AnimeRecordSettingsInput!) {
            updateAnimeRecordSettings(input: $input) {
              thresholdPercent
            }
          }
        `,
        // 送る直前に入力を作る。前の保存を待っている間に変えた項目も、まとめて送るため。
        { input: input() },
      );
      refresh();
    });
  // Simkl から戻ってきたときの結果 (drama_record_) は、ドラマの記録の欄で出す。
  const callbackError =
    search.error === undefined || search.error.startsWith('drama_record_')
      ? null
      : animeRecordCallbackError(search.error);

  return (
    <Stack gap="md">
      {modal}
      <Text size="sm" c="dimmed">
        {t('animeRecords.description')}
      </Text>
      {/* 連携すると、見たいリストの作品の放送を、予約の画面の候補に出す (#928)。 */}
      <Text size="sm" c="dimmed">
        {t('animeRecords.wishlistHint')}{' '}
        <Anchor
          size="sm"
          renderRoot={(props) => <Link {...props} to="/reservations" search={{ wishlist: true }} />}
        >
          {t('animeRecords.wishlistLink')}
        </Anchor>
      </Text>
      {callbackError !== null && (
        <Alert color="red" role="alert" withCloseButton onClose={clearSearch}>
          {t(`animeRecords.callbackErrors.${callbackError}`)}
        </Alert>
      )}
      {settings.destinations.map((status) => {
        const name: AnimeRecordDestinationName =
          status.destination === 'ANNICT' ? 'annict' : 'anilist';

        return (
          <Card key={status.destination} withBorder>
            <Stack gap="xs">
              <Group justify="space-between" wrap="wrap">
                <CardTitle icon={Clapperboard}>{destinationNames[name]}</CardTitle>
                {status.connection != null ? (
                  <MoreMenu name={destinationNames[name]} disabled={running}>
                    <Menu.Item
                      color="red"
                      leftSection={<Unlink size={16} aria-hidden />}
                      onClick={() =>
                        confirm({
                          title: t('animeRecords.disconnect'),
                          message: t('animeRecords.disconnectConfirm', {
                            name: destinationNames[name],
                          }),
                          confirmLabel: t('animeRecords.disconnect'),
                          onConfirm: () => disconnect(name),
                        })
                      }
                    >
                      {t('animeRecords.disconnect')}
                    </Menu.Item>
                  </MoreMenu>
                ) : (
                  <Button
                    size="xs"
                    disabled={running || !status.available}
                    onClick={() => connect(name)}
                  >
                    {t('animeRecords.connect')}
                  </Button>
                )}
              </Group>
              {search.connected === name && (
                <Alert color="teal" role="status" withCloseButton onClose={clearSearch}>
                  {t('animeRecords.connected', { name: destinationNames[name] })}
                </Alert>
              )}
              {status.connection != null ? (
                <Text size="sm">
                  {t('animeRecords.connectedAs', {
                    account: status.connection.accountName,
                    date: connectedAtFormat.format(new Date(status.connection.connectedAt)),
                  })}
                </Text>
              ) : (
                <Text size="sm" c="dimmed">
                  {status.available
                    ? t('animeRecords.notConnected')
                    : t('animeRecords.notRegistered')}
                </Text>
              )}
              {/* AniList は、トークンを取り消す API を持たないので、AniList の画面からも外してもらう。 */}
              {name === 'anilist' && status.connection != null && (
                <Text size="xs" c="dimmed">
                  {t('animeRecords.aniListRevokeHint')}
                </Text>
              )}
            </Stack>
          </Card>
        );
      })}
      <RecordOnDeviceSwitch />
      <RecordSettings
        initial={{
          thresholdPercent: settings.thresholdPercent,
          watchingOnFirst: settings.watchingOnFirst,
          watchingOnEpisode: settings.watchingOnEpisode,
          watchedOnLast: settings.watchedOnLast,
          notifyWishlist: settings.notifyWishlist,
        }}
        onSave={save}
      />
    </Stack>
  );
}

// RecordOnDeviceSwitch は、この端末で見たアニメを記録するかを切り替える (#1283)。見たドラマは、ドラマの欄で別に切り替える (#1649)。
// 端末ごとに保存し、ほかの端末と同期しない。変えたら、ほかの設定と同じ通知で伝える (#1740)。
function RecordOnDeviceSwitch() {
  const { t } = useTranslation();
  const [enabled, setEnabled] = useRecordOnDevice('anime');
  const deviceSave = useDeviceSave();

  return (
    <Card withBorder>
      <Switch
        label={t('animeRecords.recordOnDevice')}
        description={t('animeRecords.recordOnDeviceHelp')}
        checked={enabled}
        onChange={(event) => deviceSave(setEnabled)(event.currentTarget.checked)}
      />
    </Card>
  );
}

// sameSettings は、2 つの記録の設定が同じかどうかを返す。
function sameSettings(a: AnimeRecordSettingsInput, b: AnimeRecordSettingsInput): boolean {
  return (Object.keys(a) as (keyof AnimeRecordSettingsInput)[]).every((key) => a[key] === b[key]);
}

// RecordSettings は、見たと判定する割合と、作品の状態を変える条件 (既定ではどれも変えない) を変える。
// 保存のボタンは置かず、変えたらすぐ保存する (#1740)。割合は、打っている途中の値 (100 を打つ途中の 1 や 10) を
// 保存しないよう、欄を離れたときか Enter で、1〜100 に収まっていれば保存する。
// 保存の API は設定をまるごと置き換えるので、前の保存を待っている間に変えた項目も、送るときの最新の入力 latest にまとめる。
function RecordSettings({
  initial,
  onSave,
}: {
  initial: AnimeRecordSettingsInput;
  onSave: (input: () => AnimeRecordSettingsInput) => Promise<boolean>;
}) {
  const { t } = useTranslation();
  const [input, setInput] = useState(initial);
  const [base, setBase] = useState(initial);
  // pending は、送り終えていない保存の数。保存の途中は、読み直した値で入力を上書きしない。
  const [pending, setPending] = useState(0);
  // 読み直した値が変わり (保存した、ほかの端末で変えた)、保存の途中でなければ、入力をそれに合わせる。
  if (!sameSettings(base, initial)) {
    setBase(initial);
    if (pending === 0) {
      setInput(initial);
    }
  }
  // latest は、送るときに使う最新の入力。保存の途中でなければ、画面の入力から始める。
  const latest = useRef(initial);
  // change は、patch を当てて保存する。保存できなかったら、patch の項目のうち、後から変えていないものだけを、変える前に戻す。
  // 割合の欄は、打った値を欄に残す (AutoSaveNumberInput)。
  const change = (patch: Partial<AnimeRecordSettingsInput>) => {
    const before = pending === 0 ? input : latest.current;
    const next = { ...before, ...patch };
    latest.current = next;
    setInput(next);
    setPending((count) => count + 1);

    return onSave(() => latest.current).then((ok) => {
      setPending((count) => count - 1);
      if (!ok) {
        const reverted = { ...latest.current };
        for (const key of Object.keys(patch) as (keyof AnimeRecordSettingsInput)[]) {
          if (latest.current[key] === next[key]) {
            Object.assign(reverted, { [key]: before[key] });
          }
        }
        latest.current = reverted;
        setInput(reverted);
      }

      return ok;
    });
  };

  return (
    <Card withBorder>
      <Stack gap="sm">
        <CardTitle icon={SlidersHorizontal}>{t('animeRecords.settingsTitle')}</CardTitle>
        <AutoSaveNumberInput
          label={t('animeRecords.threshold')}
          description={t('animeRecords.thresholdHelp')}
          min={1}
          max={100}
          allowDecimal={false}
          suffix="%"
          value={initial.thresholdPercent}
          onSave={(thresholdPercent) => change({ thresholdPercent })}
        />
        <SubTitle>{t('animeRecords.statusTitle')}</SubTitle>
        <Checkbox
          label={t('animeRecords.watchingOnFirst')}
          checked={input.watchingOnFirst}
          onChange={(event) => void change({ watchingOnFirst: event.currentTarget.checked })}
        />
        <Checkbox
          label={t('animeRecords.watchingOnEpisode')}
          checked={input.watchingOnEpisode}
          onChange={(event) => void change({ watchingOnEpisode: event.currentTarget.checked })}
        />
        <Checkbox
          label={t('animeRecords.watchedOnLast')}
          description={t('animeRecords.statusHelp')}
          checked={input.watchedOnLast}
          onChange={(event) => void change({ watchedOnLast: event.currentTarget.checked })}
        />
        {/* 見たいリストの作品の放送を、視聴予約で通知する (#1234)。 */}
        <SubTitle>{t('animeRecords.notifyTitle')}</SubTitle>
        <Checkbox
          label={t('animeRecords.notifyWishlist')}
          description={t('animeRecords.notifyWishlistHelp')}
          checked={input.notifyWishlist === true}
          onChange={(event) => void change({ notifyWishlist: event.currentTarget.checked })}
        />
      </Stack>
    </Card>
  );
}
