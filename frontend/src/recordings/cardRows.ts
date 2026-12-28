import type { CSSProperties } from 'react';

// recordingCardRowCount は、録画のカードの行の数。サムネイルから日時まで、局名、タグの順に並べる。
const recordingCardRowCount = 3;

// alignedRows は、親のグリッドの count 行を、そのまま自分の行にするスタイル。横に並ぶ項目と、行の高さをそろえる。
function alignedRows(count: number): CSSProperties {
  return {
    display: 'grid',
    gridRow: `span ${count}`,
    gridTemplateRows: 'subgrid',
    // 1fr だと、長い番組名でカラムが広がる。
    gridTemplateColumns: 'minmax(0, 1fr)',
  };
}

// cardRows は、録画のカードの行のスタイル。親の行に合わせないときは、伸びた分を日時の行の下に足す。
export function cardRows(aligned: boolean): CSSProperties {
  return aligned
    ? alignedRows(recordingCardRowCount)
    : {
        display: 'grid',
        gridTemplateRows: '1fr auto auto',
        gridTemplateColumns: 'minmax(0, 1fr)',
      };
}

// recordingCellRows は、カードと、その下の当たった字幕を入れる枠のスタイル。
// 字幕の数は録画ごとに違うので、行を分けないと、字幕の少ない録画のカードが縦に伸びて、中が空く。
export const recordingCellRows = alignedRows(recordingCardRowCount + 1);
