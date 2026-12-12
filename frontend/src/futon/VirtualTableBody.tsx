import { Table } from '@mantine/core';
import {
  defaultRangeExtractor,
  measureElement,
  observeElementRect,
  useVirtualizer,
} from '@tanstack/react-virtual';
import { memo, useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from 'react';

type Props<T> = {
  items: readonly T[];
  // viewport は、テーブルを入れた、スクロールする枠。
  viewport: RefObject<HTMLDivElement | null>;
  // estimateSize は、描く前に見積もる、1 行の高さ (px)。描いた行は、実際の高さを計測し直す。
  estimateSize: number;
  // columns は、カラムの数。描かない行の分の高さを埋める行に使う。
  columns: number;
  getKey: (item: T) => string;
  renderCells: (item: T) => ReactNode;
};

// VirtualTableBody は、件数の多いテーブルの行を、スクロールする枠 viewport に見えている分と、その前後だけ描く。
// 描かない行の分は、高さだけの行で埋めて、スクロールバーの長さとスクロールの位置を保つ。
// 最後にフォーカスした行は、ほかの行にフォーカスが移るまで、見えなくなっても描き続ける。打ちかけの値と、
// 欄を離れたときの保存の結果 (値の誤りの理由など) を失わないようにする。
export function VirtualTableBody<T>({
  items,
  viewport,
  estimateSize,
  columns,
  getKey,
  renderCells,
}: Props<T>) {
  const body = useRef<HTMLTableSectionElement | null>(null);
  // scrollMargin は、枠の上端から、最初の行までの高さ (見出しの行の分)。
  const [scrollMargin, setScrollMargin] = useState(0);
  const [focused, setFocused] = useState<number | null>(null);
  // 幅が変わって見出しが折り返すと、見出しの行の高さが変わるので、テーブルの大きさが変わるたびに計測し直す。
  useLayoutEffect(() => {
    const element = body.current;
    const table = element?.parentElement;
    if (element == null || table == null) {
      return;
    }
    const update = () => setScrollMargin(element.offsetTop);
    update();
    const observer = new ResizeObserver(update);
    observer.observe(table);

    return () => observer.disconnect();
  }, []);

  // fallbackHeight は、枠の高さを計測できないときに仮に使う高さ。最初の 10 行を描く。
  const fallbackHeight = estimateSize * 10;
  // TanStack Virtual の useVirtualizer は React Compiler が最適化できないので、このコンポーネントは最適化の対象から外れる。
  // 行は VirtualRow を memo で包んで、描き直しを省く。
  // oxlint-disable-next-line react/incompatible-library -- 行の仮想化に使っていて、替えのライブラリがないため
  const virtualizer = useVirtualizer({
    count: items.length,
    getScrollElement: () => viewport.current,
    estimateSize: () => estimateSize,
    overscan: 8,
    scrollMargin,
    // 枠や行の高さを 0 と計測したとき (隠れている枠、テストの環境) は、見積もりで描く。0 のままだと、1 行も描かない。
    initialRect: { width: 0, height: fallbackHeight },
    observeElementRect: (instance, callback) =>
      observeElementRect(instance, (rect) =>
        callback(rect.height > 0 ? rect : { width: rect.width, height: fallbackHeight }),
      ),
    measureElement: (element, entry, instance) =>
      measureElement(element, entry, instance) || estimateSize,
    getItemKey: (index) => getKey(items[index]!),
    rangeExtractor: (range) => {
      const indexes = defaultRangeExtractor(range);
      if (focused === null || focused >= items.length || indexes.includes(focused)) {
        return indexes;
      }

      return [...indexes, focused].sort((a, b) => a - b);
    },
  });

  const rows: ReactNode[] = [];
  // end は、直前に描いた行の下端。描かない行があれば、その高さの行で埋める。
  let end = scrollMargin;
  const spacer = (key: string, height: number) =>
    height > 0 && (
      <tr key={key} aria-hidden style={{ height, background: 'none' }}>
        <td colSpan={columns} aria-hidden style={{ padding: 0, border: 0 }} />
      </tr>
    );
  for (const row of virtualizer.getVirtualItems()) {
    rows.push(spacer(`spacer-${row.index}`, row.start - end));
    const item = items[row.index]!;
    rows.push(
      <VirtualRow
        key={row.key}
        index={row.index}
        item={item}
        measure={virtualizer.measureElement}
        renderCells={renderCells}
        onFocusChange={setFocused}
      />,
    );
    end = row.end;
  }
  rows.push(spacer('spacer-end', virtualizer.getTotalSize() + scrollMargin - end));

  return <Table.Tbody ref={body}>{rows}</Table.Tbody>;
}

type VirtualRowProps<T> = {
  index: number;
  item: T;
  measure: (element: HTMLTableRowElement | null) => void;
  renderCells: (item: T) => ReactNode;
  onFocusChange: (index: number) => void;
};

// VirtualRow は、VirtualTableBody の 1 行。VirtualTableBody はスクロールのたびに描き直すが、
// useVirtualizer を使うので React Compiler の最適化から外れる。行は memo で包み、内容が変わらない行は描き直さない。
const VirtualRow = memo(function VirtualRow<T>({
  index,
  item,
  measure,
  renderCells,
  onFocusChange,
}: VirtualRowProps<T>) {
  return (
    <tr
      data-index={index}
      // 見出しの行の次から数える、行の番号。描かない行があっても、支援技術に何行目かを伝える。
      aria-rowindex={index + 2}
      ref={measure}
      // 縞は、Mantine の既定では行の並び (nth-of-type) で決まり、高さを埋める行が入るとずれるので、行の番号で決める。
      style={{ backgroundColor: index % 2 === 0 ? 'var(--table-striped-color)' : 'transparent' }}
      onFocus={() => onFocusChange(index)}
    >
      {renderCells(item)}
    </tr>
  );
}) as <T>(props: VirtualRowProps<T>) => ReactNode;
