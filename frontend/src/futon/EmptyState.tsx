import { Alert, Text } from '@mantine/core';
import type { LucideIcon } from 'lucide-react';
import type { ReactNode } from 'react';

type Props = {
  icon: LucideIcon;
  // title は、何もないことを伝える見出し。
  title: ReactNode;
} & (
  | {
      // hint は、次にどうすればよいかの手がかり。空の値を渡して省けないようにする。
      hint: Exclude<ReactNode, null | undefined | boolean>;
      noHint?: never;
    }
  | {
      hint?: never;
      // noHint は、手がかりを省く理由。
      // no-action: 何もないのがふつうの状態か、待つほかになく、利用者がすることがない。
      // add-form: 追加する欄やボタンが、同じカードのすぐ上にある。
      // in-title: 見出しに、何をすればよいかまで書いてある。
      noHint: 'no-action' | 'add-form' | 'in-title';
    }
);

// EmptyState は、一覧が空のときに出す表示。見出しと手がかりの 2 行にし、何の一覧かが分かるアイコンを添える。
export function EmptyState({ icon: Icon, title, hint }: Props) {
  return (
    // 冬の雪 (SeasonalOverlay) を、枠の上に積もらせる。
    // Alert の既定の役割 (alert) だと、空の一覧を失敗と同じ緊急の警告として読み上げるので、status にする。
    <Alert
      color="gray"
      role="status"
      icon={<Icon size={20} aria-hidden />}
      title={title}
      data-snow-ledge
    >
      {hint !== undefined && (
        <Text size="sm" c="dimmed">
          {hint}
        </Text>
      )}
    </Alert>
  );
}
