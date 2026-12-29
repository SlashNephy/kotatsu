import { ActionIcon, Menu } from '@mantine/core';
import { EllipsisVertical } from 'lucide-react';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

type Props = {
  // name は、操作の対象の名前。同じ「⋮」が並んでも、読み上げで見分けられるようにする。
  name: string;
  disabled?: boolean;
  loading?: boolean;
  // children は、メニューの項目 (Menu.Item)。
  children: ReactNode;
};

// MoreMenu は、頻度の低い操作 (削除、外部サイトへのリンクなど) をまとめる「⋮」のメニュー。
export function MoreMenu({ name, disabled = false, loading = false, children }: Props) {
  const { t } = useTranslation();

  return (
    <Menu position="bottom-end" withinPortal>
      <Menu.Target>
        <ActionIcon
          variant="subtle"
          color="gray"
          disabled={disabled}
          loading={loading}
          aria-label={t('moreActions', { name })}
        >
          <EllipsisVertical size={18} aria-hidden />
        </ActionIcon>
      </Menu.Target>
      <Menu.Dropdown>{children}</Menu.Dropdown>
    </Menu>
  );
}
