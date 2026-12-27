import { ActionIcon, Popover, Text } from '@mantine/core';
import { Info } from 'lucide-react';
import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

type Props = {
  // name は、説明する欄の名前。同じアイコンが並んでも、読み上げで見分けられるようにする。
  name: string;
  // children は、説明の文。
  children: ReactNode;
};

// InfoPopover は、欄の名前の横に置き、押すと説明を出す info のアイコン。
// ホバーのない端末でも読めるよう、ツールチップでなく、押して開くポップオーバーにする。
export function InfoPopover({ name, children }: Props) {
  const { t } = useTranslation();
  const [opened, setOpened] = useState(false);

  return (
    // 開いたらフォーカスを説明に移し、読み上げと Esc で閉じる操作が続くようにする。
    <Popover opened={opened} onChange={setOpened} width={280} withArrow trapFocus returnFocus>
      <Popover.Target>
        <ActionIcon
          type="button"
          variant="subtle"
          color="gray"
          aria-label={t('showDescription', { name })}
          onClick={() => setOpened((value) => !value)}
        >
          <Info size={18} aria-hidden />
        </ActionIcon>
      </Popover.Target>
      <Popover.Dropdown>
        {/* URL のような長い語も、枠の中で折り返す。 */}
        <Text size="sm" style={{ overflowWrap: 'anywhere' }}>
          {children}
        </Text>
      </Popover.Dropdown>
    </Popover>
  );
}
