import {
  ActionIcon,
  Anchor,
  AppShell,
  Burger,
  Group,
  Stack,
  Title,
  Tooltip,
  useMantineTheme,
} from '@mantine/core';
import { useDisclosure, useMediaQuery } from '@mantine/hooks';
import { createRootRoute, Link, Outlet, useMatches, useRouterState } from '@tanstack/react-router';
import { HardDrive } from 'lucide-react';
import { Suspense, useEffect, useId, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, useRelayEnvironment } from 'react-relay';
import type { Environment } from 'relay-runtime';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import { PreferencesSync } from '../settings/PreferencesSync';
import { SettingsLayout } from '../settings/SettingsLayout';

import { UserMenu } from '../auth/UserMenu';
import { ViewerSwitchGuard } from '../auth/ViewerSwitchGuard';
import { noticeViewer } from '../auth/viewerSwitch';
import UserMenuQueryNode from '../auth/__generated__/UserMenuQuery.graphql';
import {
  DataChangesProvider,
  DataChangesSubscriber,
  useSessionChecks,
} from '../changes/DataChanges';
import {
  ColorSchemeToggle,
  ErrorBoundary,
  useDocumentTitle,
  useThemeColor,
  PageTitle,
} from '../futon';
import { NotificationBell } from '../notifications/NotificationBell';
import { HeaderSearch } from '../search/HeaderSearch';
import { useOfflineRecordings } from '../offline/store';
import { appIconUrl, useAppIcon } from '../settings/appIcon';
import { ConnectionStatus } from '../relay/ConnectionStatus';
import type { RootNavQuery } from './__generated__/RootNavQuery.graphql';
import type { RootViewerQuery } from './__generated__/RootViewerQuery.graphql';
import classes from './__root.module.css';
import { LineupBanner, RememberedLineupAlert } from '../notifications/LineupBanner';
import { WatchHost, WatchHostProvider } from '../yunomi/WatchHost';
import { UnknownDRCSReporter } from '../yunomi/UnknownDRCSReporter';
import { OfflineResumer } from '../offline/OfflineResumer';
import { SeasonalOverlay } from '../seasons/SeasonalOverlay';

declare module '@tanstack/react-router' {
  interface StaticDataRouteOption {
    // fluid は、本文の幅の上限を外す画面に付ける。
    fluid?: boolean;
    // narrow は、入力欄とスイッチが並ぶ設定の画面に付け、本文の幅を狭くする。
    narrow?: boolean;
    // settingsNav は、設定の各画面に付け、広い画面で左に設定の一覧を出す。
    settingsNav?: boolean;
  }
}

export const Route = createRootRoute({
  component: RootLayout,
  notFoundComponent: NotFound,
});

// navItems は、ヘッダー (広い画面) とナビゲーションの引き出し (狭い画面) に出すリンク。
// ホームはアプリ名から、設定はユーザーのメニューから開くので、ここには並べない。
// watch は、そのリンクの画面から開く視聴の画面のパス。視聴の画面は /play の下にあるので、そこにいる間もこのリンクを今いる画面として示す。
const navItems = [
  { to: '/live', key: 'nav.live', watch: '/play/live/' },
  { to: '/guide', key: 'nav.guide' },
  { to: '/search', key: 'nav.search' },
  { to: '/reservations', key: 'nav.reservations' },
  { to: '/rules', key: 'nav.rules' },
  { to: '/recordings', key: 'nav.recordings', watch: '/play/recording/' },
] as const;

// animeNavItem は、管理者がアニメの連携を有効にしているときだけ出す、視聴管理の画面へのリンク (#1231)。
const animeNavItem = { to: '/anime', key: 'nav.anime' } as const;
// dramaNavItem は、管理者が TMDB との連携を有効にしているときだけ出す、ドラマの視聴管理の画面へのリンク (#1652)。
const dramaNavItem = { to: '/drama', key: 'nav.drama' } as const;

type NavItem = (typeof navItems)[number] | typeof animeNavItem | typeof dramaNavItem;

// RootLayout は、すべての画面の枠。広い画面では、ヘッダーにリンクを並べる。
// 狭い画面では、リンクが収まらず重なるので、ヘッダーのボタンで開く引き出しに移す。
// ログインしていない間 (ログインと初回セットアップの画面) は、使えないリンクと通知を出さず、配色の切り替えだけを出す。
function RootLayout() {
  const { t } = useTranslation();
  const [opened, { toggle, close }] = useDisclosure(false);
  // 広い画面では引き出しを開かない (ヘッダーにリンクを並べる)。閉じた引き出しは画面の外に残るので、
  // Tab の順と支援技術から外す。外さないと、見えないリンクにフォーカスが移る (#2532)。
  const theme = useMantineTheme();
  const wide = useMediaQuery(`(min-width: ${theme.breakpoints.sm})`) ?? false;
  const navbarId = useId();
  const fluid = useMatches({
    select: (matches) => matches.some((match) => match.staticData.fluid),
  });
  const narrow = useMatches({
    select: (matches) => matches.some((match) => match.staticData.narrow),
  });
  const settingsNav = useMatches({
    select: (matches) => matches.some((match) => match.staticData.settingsNav),
  });
  useThemeColor();
  // ヘッダーのロゴは、外観の設定で選んだアイコンにする (#1665)。
  const [appIcon] = useAppIcon();
  // アプリのアイコンと名前は、押すとホームを開く。アイコンは飾りなので、読み上げない。
  const brand = (
    <Title order={1} size="h3">
      <Anchor
        component={Link}
        to="/"
        inherit
        c="inherit"
        underline="never"
        onClick={close}
        className={classes.brand}
      >
        <img
          src={appIconUrl(appIcon)}
          alt=""
          width={36}
          height={36}
          className={classes.brandIcon}
        />
        {t('app.name')}
      </Anchor>
    </Title>
  );

  // データの変更は、ヘッダーで購読し、画面全体に配信する (#503)。
  return (
    <DataChangesProvider>
      <WatchHostProvider>
        <AppShell
          // ステータスバーの下まで描くときは、その分だけヘッダーを高くする (#425)。本文の上の余白も、この高さに揃う。
          header={{ height: 'calc(64px + env(safe-area-inset-top))' }}
          navbar={{ width: 240, breakpoint: 'sm', collapsed: { mobile: !opened, desktop: true } }}
          padding="md"
        >
          {/* 最初の Tab で出る、本文へ移るリンク (#2550)。ヘッダーのリンクを通らずに本文の操作へ進める。 */}
          <a
            href="#main"
            className={classes.skipLink}
            onClick={(event) => {
              event.preventDefault();
              document.getElementById('main')?.focus();
            }}
          >
            {t('nav.skipToMain')}
          </a>
          <AppShell.Header className={classes.shellHeader}>
            <SignedIn
              fallback={
                <Group
                  h="100%"
                  px="md"
                  justify="space-between"
                  wrap="nowrap"
                  className={classes.header}
                  data-fluid={fluid || undefined}
                  data-app-header
                >
                  {brand}
                  <Group gap="md" wrap="nowrap">
                    <OfflineShortcut />
                    <ColorSchemeToggle />
                  </Group>
                </Group>
              }
            >
              <Group
                h="100%"
                px="md"
                justify="space-between"
                wrap="nowrap"
                className={classes.header}
                data-fluid={fluid || undefined}
                // 視聴の画面ではヘッダーの幅を視聴の画面の並びに合わせる (WatchLayout.module.css)。
                data-app-header
              >
                <Group gap="lg" wrap="nowrap" className={classes.headerStart}>
                  <Burger
                    opened={opened}
                    onClick={toggle}
                    hiddenFrom="sm"
                    size="sm"
                    aria-label={t('nav.menu')}
                    aria-expanded={opened}
                    aria-controls={navbarId}
                  />
                  {brand}
                  <Group gap="md" component="nav" visibleFrom="sm">
                    <NavLinks size="sm" />
                  </Group>
                </Group>
                <Group gap="md" wrap="nowrap" className={classes.headerEnd}>
                  <DataChangesSubscriber />
                  <ViewerSwitchGuard />
                  {/* 視聴の画面に出た、置き換えられなかった外字を、管理者が登録できるようサーバーへ送る (#2926)。 */}
                  <UnknownDRCSReporter />
                  {/* 端末をまたいで同期する設定を、サーバーと揃える (#1862)。読めなくても、ヘッダーは出す。 */}
                  <ErrorBoundary fallback={() => null}>
                    <Suspense fallback={null}>
                      <PreferencesSync />
                    </Suspense>
                  </ErrorBoundary>
                  <ConnectionStatus />
                  <HeaderSearch />
                  <NotificationBell />
                  <UserMenu />
                </Group>
              </Group>
            </SignedIn>
          </AppShell.Header>
          <AppShell.Navbar
            id={navbarId}
            className={classes.shellNavbar}
            component="nav"
            aria-label={t('nav.menu')}
            inert={!opened || wide}
          >
            <SignedIn fallback={null}>
              <Stack gap="sm">
                <NavLinks onClick={close} />
              </Stack>
            </SignedIn>
          </AppShell.Navbar>
          {/* 閉じる前に始めた端末への保存を、続きから保存するか、進み具合を出す (#2837)。オフラインで開くと、自分のユーザーを
              読めずログインしていない扱いになるので、ログインの内側に置かない。 */}
          <OfflineResumer />
          {/* 季節に合わせた飾り (冬の雪) を、画面の全体に重ねる。 */}
          <SeasonalOverlay />
          <AppShell.Main id="main" tabIndex={-1} className={classes.shellMain}>
            <div
              className={classes.content}
              data-fluid={fluid || undefined}
              // 設定の各画面では、幅を狭くするのは右の画面だけにする。左の一覧の分まで狭めない。
              data-narrow={(narrow && !settingsNav) || undefined}
            >
              {/* 衛星の局のラインナップの変化を、管理者に通知する (#1519)。読めなくても、本文は出す。 */}
              <SignedIn fallback={null} loading={<RememberedLineupAlert />}>
                <LineupBanner />
              </SignedIn>
              {settingsNav ? (
                <SettingsLayout narrow={narrow}>
                  <Outlet />
                </SettingsLayout>
              ) : (
                <Outlet />
              )}
              {/* 視聴の画面は、ルートの下ではなく、ここで描く (#1602)。 */}
              <WatchHost />
            </div>
          </AppShell.Main>
        </AppShell>
      </WatchHostProvider>
    </DataChangesProvider>
  );
}

// SignedIn は、ログインしていれば children を、していなければ (自分のユーザーを読めなければ) fallback を出す。
// 読み込みの間は、ヘッダーが空にならないよう、fallback を出す。
// 読み込みに一度失敗しても、画面を移ると読み直す。読めている間は、画面を移っても作り直さない。
// 作り直すと、ヘッダーが描き直されてちらつき、データの変更の購読もつなぎ直すため。
// 読み込みの間だけ別の表示にするときは、loading を渡す。
function SignedIn({
  children,
  fallback,
  loading = fallback,
}: {
  children: ReactNode;
  fallback: ReactNode;
  loading?: ReactNode;
}) {
  const pathname = useRouterState({ select: (state) => state.location.pathname });

  return (
    <ErrorBoundary resetKey={pathname} fallback={() => fallback}>
      <Suspense fallback={loading}>
        <ViewerGate>{children}</ViewerGate>
      </Suspense>
    </ErrorBoundary>
  );
}

const rootViewerQuery = graphql`
  query RootViewerQuery {
    viewer {
      id
      username
      role
    }
  }
`;

// ViewerGate は、自分のユーザーを読めたときだけ children を出す。読めなければ、読み込みが例外を投げる。
// 失敗した読み込みは Relay が保持しているので、ErrorBoundary が描き直すときに読み直す。読めた後は、ストアの値を使う。
// ヘッダーが読むクエリは、自分のユーザーを読み終えてから送ると、その分だけ仮のヘッダーが長く出るので、同時に送り始める。
// データの変更の購読がログインしていないために拒否されたら、ストアの値を使わずに読み直す (#2338)。
// セッションが切れていれば、読み込みが 401 で失敗し、ログインしていないときの fallback になる。
function ViewerGate({ children }: { children: ReactNode }) {
  const environment = useRelayEnvironment();
  const sessionChecks = useSessionChecks();
  useState(() => prefetchHeaderQueries(environment));
  const { viewer } = useLazyLoadQuery<RootViewerQuery>(
    rootViewerQuery,
    {},
    sessionChecks === 0
      ? { fetchPolicy: 'store-or-network' }
      : { fetchPolicy: 'network-only', fetchKey: `session${sessionChecks}` },
  );
  // 画面を出したときのユーザーを保存する。後で別に読むと、読み終える前にほかのタブで切り替わったことに気づけない (#3326)。
  useEffect(() => noticeViewer(environment, viewer.id), [environment, viewer.id]);

  return children;
}

// prefetchHeaderQueries は、ヘッダーのリンクとユーザーのメニューのクエリを送り始める。描画するときの読み込みは、送っている途中のものに合流し、
// ストアにあれば送らない。失敗は、描画するときの読み込みが扱う。
function prefetchHeaderQueries(environment: Environment) {
  for (const query of [rootNavQuery, UserMenuQueryNode]) {
    fetchQuery(environment, query, {}, { fetchPolicy: 'store-or-network' }).subscribe({
      error: () => undefined,
    });
  }
}

const rootNavQuery = graphql`
  query RootNavQuery {
    animeRecordSettings {
      enabled
    }
    systemSettings {
      dramaLinkingEnabled
    }
  }
`;

// NavLinks は、ヘッダーと引き出しに並べるリンク。視聴管理の画面へのリンクは、管理者がアニメの連携を有効にしているときだけ出す (#1231)。
// ドラマの視聴管理の画面へのリンクは、TMDB との連携を有効にしているときだけ出す (#1652)。
// 連携の設定を読めない間と、読めなかったときは、ほかのリンクだけを出す (ヘッダーまで出なくならないようにする)。
function NavLinks({ size, onClick }: { size?: 'sm'; onClick?: () => void }) {
  const fallback = <NavAnchors items={navItems} size={size} onClick={onClick} />;

  return (
    <ErrorBoundary fallback={() => fallback}>
      <Suspense fallback={fallback}>
        <AnimeAwareNavLinks size={size} onClick={onClick} />
      </Suspense>
    </ErrorBoundary>
  );
}

function AnimeAwareNavLinks({ size, onClick }: { size?: 'sm'; onClick?: () => void }) {
  const data = useLazyLoadQuery<RootNavQuery>(
    rootNavQuery,
    {},
    { fetchPolicy: 'store-or-network' },
  );
  const items: NavItem[] = [
    ...navItems,
    ...(data.animeRecordSettings.enabled ? [animeNavItem] : []),
    ...(data.systemSettings.dramaLinkingEnabled ? [dramaNavItem] : []),
  ];

  return <NavAnchors items={items} size={size} onClick={onClick} />;
}

function NavAnchors({
  items,
  size,
  onClick,
}: {
  items: readonly NavItem[];
  size?: 'sm';
  onClick?: () => void;
}) {
  const { t } = useTranslation();
  const pathname = useRouterState({ select: (state) => state.location.pathname });

  return items.map((item) => (
    <Anchor
      key={item.to}
      component={Link}
      to={item.to}
      className={classes.navLink}
      {...('watch' in item && pathname.startsWith(item.watch)
        ? { 'data-watching': true, 'aria-current': 'page' as const }
        : {})}
      size={size}
      onClick={onClick}
    >
      {t(item.key)}
    </Anchor>
  ));
}

// OfflineShortcut は、ログインしていないとき (オフラインで自分のユーザーを読めないときを含む) のヘッダーに出す、
// 端末に保存した録画 (#480) へのリンク。オフラインでは、ほかのリンクが出ないので、ここから開けるようにする。
// 保存した録画がなければ出さない。
function OfflineShortcut() {
  const { t } = useTranslation();
  const { saved } = useOfflineRecordings();
  if (saved === null || saved.length === 0) {
    return null;
  }

  return (
    <Tooltip label={t('nav.offline')}>
      <ActionIcon
        component={Link}
        to="/offline"
        variant="subtle"
        size="lg"
        aria-label={t('nav.offline')}
      >
        <HardDrive size={20} aria-hidden />
      </ActionIcon>
    </Tooltip>
  );
}

function NotFound() {
  const { t } = useTranslation();
  useDocumentTitle([t('notFound.title')]);

  return (
    <Stack gap="xs">
      <PageTitle>{t('notFound.title')}</PageTitle>
      <Anchor component={Link} to="/">
        {t('notFound.back')}
      </Anchor>
    </Stack>
  );
}
