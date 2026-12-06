import { ActionIcon, Menu } from '@mantine/core';
import { EllipsisVertical, Search } from 'lucide-react';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

import { filmarksSearchURL } from './filmarks';
import { streamingSearch } from './streaming';

type TitleMenuProps = {
  genres: readonly { readonly lv1: number; readonly lv2: number }[];
  // workTitle は、tenban が番組名から読んだ作品名 (Program.workTitle、Recording.workTitle)。
  workTitle: string;
  // anime は、しょぼいカレンダーの話に結びついているかどうか。アニメの記録先へのリンクがあるので、Filmarks では探さない。
  anime: boolean;
  service: { readonly name: string; readonly channelType: { readonly type: string } };
  // label は、メニューを開くボタンの名前。渡さなければ「ほかのサイトで探す」。
  label?: string;
  // children は、探すリンクの後ろに足す項目 (録画の削除など)。
  children?: ReactNode;
};

// TitleMenu は、番組と録画の詳細の番組名の横に置く三点のメニュー。作品名でほかのサイトを探すリンクと、
// 渡された項目 (録画の削除など) をまとめる。
// ドラマと映画は Filmarks (#1650)、地上波の局の番組は見逃し配信のサービス (TVer、NHK ONE。#1354) で探す。
// どれも外部のサイトへ移る補助の操作なので、作品の欄に並べず、メニューにしまう。探すサイトも項目もなければ、何も出さない。
export function TitleMenu({ genres, workTitle, anime, service, label, children }: TitleMenuProps) {
  const { t } = useTranslation();
  const filmarks = filmarksSearchURL(genres, workTitle, anime);
  const streaming = streamingSearch(service, workTitle);
  const links = [
    ...(filmarks != null ? [{ label: t('guide.detail.searchFilmarks'), href: filmarks }] : []),
    ...(streaming !== null
      ? [
          {
            label: t(
              streaming.service === 'nhk' ? 'guide.detail.searchNhkOne' : 'guide.detail.searchTver',
            ),
            href: streaming.url,
          },
        ]
      : []),
  ];
  if (links.length === 0 && children == null) {
    return null;
  }

  return (
    <Menu position="bottom-end" withinPortal>
      <Menu.Target>
        <ActionIcon
          variant="subtle"
          color="gray"
          aria-label={label ?? t('guide.detail.searchElsewhere')}
        >
          <EllipsisVertical size={16} aria-hidden />
        </ActionIcon>
      </Menu.Target>
      <Menu.Dropdown>
        {links.map((link) => (
          <Menu.Item
            key={link.href}
            component="a"
            href={link.href}
            target="_blank"
            rel="noopener noreferrer"
            leftSection={<Search size={14} aria-hidden />}
          >
            {link.label}
          </Menu.Item>
        ))}
        {links.length > 0 && children != null && <Menu.Divider />}
        {children}
      </Menu.Dropdown>
    </Menu>
  );
}
