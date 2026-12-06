import { useEffect, useState } from 'react';

// useComposing は、日本語入力などで、文字を変換している途中かどうかを返す (#2564)。
// 変換の途中も入力欄の値は変わるので、値の変化をきっかけに自動で検索する画面は、確定するまで待つのに使う。
// どの入力欄で変換していても true にする。変換を確定するか取り消すと false に戻る。
export function useComposing(): boolean {
  const [composing, setComposing] = useState(false);

  useEffect(() => {
    const start = () => setComposing(true);
    const end = () => setComposing(false);
    // 入力欄の外の要素に止められても受け取れるよう、捕捉の段階で聞く。
    document.addEventListener('compositionstart', start, true);
    document.addEventListener('compositionend', end, true);
    // 変換の途中でフォーカスが外れたときは、compositionend が届かないブラウザがあるので、待ち続けないようにする。
    document.addEventListener('focusout', end, true);

    return () => {
      document.removeEventListener('compositionstart', start, true);
      document.removeEventListener('compositionend', end, true);
      document.removeEventListener('focusout', end, true);
    };
  }, []);

  return composing;
}
