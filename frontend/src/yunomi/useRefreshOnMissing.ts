import { useEffect, useRef } from 'react';

// useRefreshOnMissing は、読み直していない間に missing が偽から真に変わったときに、1 回だけ refresh を呼ぶ (#2813)。
// key は、読み直すたびに変わる値 (番組を読んだ時刻)。読み直した結果で真になったときは、もう一度読み直しても同じなので呼ばない。
// 描き始めから真のときと、真のまま描き直したときも呼ばない。
export function useRefreshOnMissing(missing: boolean, key: number, refresh: () => void): void {
  const previous = useRef({ missing, key });
  useEffect(() => {
    const was = previous.current;
    previous.current = { missing, key };
    if (missing && !was.missing && key === was.key) {
      refresh();
    }
  }, [missing, key, refresh]);
}
