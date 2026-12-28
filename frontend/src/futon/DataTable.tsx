import { Table, type TableProps, type TableStylesNames } from '@mantine/core';
import type { CSSProperties } from 'react';

type Props = Omit<TableProps, 'striped' | 'withRowBorders' | 'withTableBorder' | 'styles'> & {
  styles?: Partial<Record<TableStylesNames, CSSProperties>>;
};

// DataTable は、アプリのテーブルの組み方をそろえる。罫線を引かず、縞模様で行を見分け、見出しの行に色を付ける。
// 縞と見出しの色は、テーマの --kotatsu-table-striped と --kotatsu-table-header で決める。
// 行のどこを押しても開くテーブルだけ、highlightOnHover を付けて、押せることを示す。
export function DataTable({ styles, ...props }: Props) {
  return (
    <Table
      verticalSpacing="xs"
      // 冬の雪 (SeasonalOverlay) を、見出しの行の上に薄く積もらせる。すぐ上の説明に掛からない高さにする。
      data-snow-ledge="thin"
      {...props}
      striped
      withRowBorders={false}
      styles={{
        ...styles,
        thead: {
          backgroundColor: 'var(--kotatsu-table-header)',
          // stickyHeader のとき、Mantine は見出しのセルを --mantine-color-body で塗り、見出しの行の色を隠す。見出しの行の中だけ置き換える。
          ['--mantine-color-body' as string]: 'var(--kotatsu-table-header)',
          ...styles?.thead,
        },
      }}
    />
  );
}
