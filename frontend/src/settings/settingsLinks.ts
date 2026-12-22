import {
  Activity,
  Bell,
  CalendarDays,
  Captions,
  Palette,
  CircleDot,
  DatabaseBackup,
  HardDrive,
  Hourglass,
  Link2,
  ListChecks,
  Logs,
  MonitorPlay,
  MonitorSmartphone,
  Plug,
  Rewind,
  ScrollText,
  ShieldCheck,
  Tv,
  Users,
  type LucideIcon,
} from 'lucide-react';
import { useTranslation } from 'react-i18next';

// 設定のメニュー (/settings) と、広い画面で設定の各画面の左に出す一覧は、同じリンクを並べる (設計書 10.3)。

// body は、メニューに出す画面の説明 (settings.pages.*.summary)。その画面で何を変えるかを、一般的な言葉で書く。
// 画面の中の項目 (アイコンの猫、季節の飾りなど) を並べると、項目を足すたびに説明を直すことになる。
export type SettingsLink = { to: string; title: string; body: string; icon: LucideIcon };

export type SettingsLinkGroup = { title: string; links: SettingsLink[] };

// useSettingsLinks は、だれでも開ける設定の画面へのリンク。
export function useSettingsLinks(): SettingsLink[] {
  const { t } = useTranslation();
  return [
    {
      to: '/settings/player',
      icon: MonitorPlay,
      title: t('settings.pages.player.title'),
      body: t('settings.pages.player.summary'),
    },
    {
      to: '/settings/guide',
      icon: CalendarDays,
      title: t('settings.pages.guide.title'),
      body: t('settings.pages.guide.summary'),
    },
    {
      to: '/settings/appearance',
      icon: Palette,
      title: t('settings.pages.appearance.title'),
      body: t('settings.pages.appearance.summary'),
    },
    {
      to: '/settings/notifications',
      icon: Bell,
      title: t('notifications.settingsTitle'),
      body: t('settings.notificationsSummary'),
    },
    {
      to: '/settings/account',
      icon: Link2,
      title: t('settings.pages.account.title'),
      body: t('settings.pages.account.summary'),
    },
    {
      to: '/settings/security',
      icon: ShieldCheck,
      title: t('settings.pages.security.title'),
      body: t('settings.pages.security.summary'),
    },
    {
      to: '/settings/sessions',
      icon: MonitorSmartphone,
      title: t('settings.pages.sessions.title'),
      body: t('settings.pages.sessions.summary'),
    },
    {
      to: '/network-activity',
      icon: Activity,
      title: t('settings.pages.networkActivity.title'),
      body: t('settings.pages.networkActivity.summary'),
    },
  ];
}

// useAdminLinkGroups は、管理者向けの画面へのリンク。
// 録画にかかわるもの、人と外部のサービスにかかわるもの、状態を確認するものに分ける (設計書 10.3)。
export function useAdminLinkGroups(): SettingsLinkGroup[] {
  const { t } = useTranslation();
  return [
    {
      title: t('settings.adminGroups.recording'),
      links: [
        {
          to: '/admin/recording',
          title: t('admin.recording.title'),
          body: t('admin.recording.summary'),
          icon: CircleDot,
        },
        {
          to: '/admin/services',
          title: t('admin.services.title'),
          body: t('admin.services.summary'),
          icon: Tv,
        },
        {
          to: '/admin/timeshift',
          title: t('admin.timeshift.title'),
          body: t('admin.timeshift.summary'),
          icon: Rewind,
        },
        {
          to: '/admin/storage',
          title: t('admin.storage.title'),
          body: t('admin.storage.summary'),
          icon: HardDrive,
        },
        {
          to: '/admin/captions',
          title: t('admin.captions.title'),
          body: t('admin.captions.summary'),
          icon: Captions,
        },
        {
          to: '/admin/retention',
          title: t('admin.retention.title'),
          body: t('admin.retention.summary'),
          icon: Hourglass,
        },
      ],
    },
    {
      title: t('settings.adminGroups.people'),
      links: [
        {
          to: '/admin/users',
          title: t('admin.users.title'),
          body: t('admin.users.summary'),
          icon: Users,
        },
        {
          to: '/admin/integrations',
          title: t('admin.integrations.title'),
          body: t('admin.integrations.summary'),
          icon: Plug,
        },
      ],
    },
    {
      title: t('settings.adminGroups.status'),
      links: [
        {
          to: '/admin/system',
          title: t('admin.system.title'),
          body: t('admin.system.summary'),
          icon: Activity,
        },
        {
          to: '/admin/backup',
          title: t('admin.backup.title'),
          body: t('admin.backup.summary'),
          icon: DatabaseBackup,
        },
        {
          to: '/admin/audit',
          title: t('admin.audit.title'),
          body: t('admin.audit.summary'),
          icon: ScrollText,
        },
        {
          to: '/admin/jobs',
          title: t('admin.jobs.title'),
          body: t('admin.jobs.summary'),
          icon: ListChecks,
        },
        {
          to: '/admin/logs',
          title: t('admin.logs.title'),
          body: t('admin.logs.summary'),
          icon: Logs,
        },
      ],
    },
  ];
}
