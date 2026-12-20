import { useEffect } from 'react';
import { useTranslation } from 'react-i18next';

import { resumeWithNotice } from './saveNotice';

// resumed は、このページで、閉じる前に始めた保存を拾ったか。ログインし直すなどで描き直しても、1 回だけ拾う。
let resumed = false;

// OfflineResumer は、ページを開いたときに、閉じる前に始めた端末への保存を拾い、進み具合を通知で出す (#2837、設計書 7.8)。
// 止まったところから続きを保存するもの (Background Fetch のないブラウザ) と、ブラウザが受け取っている途中のものがある。何も描かない。
export function OfflineResumer() {
  const { t } = useTranslation();

  useEffect(() => {
    if (resumed || typeof navigator.storage?.getDirectory !== 'function') {
      return;
    }
    // オフラインで開いたとき (保存した録画を見るときなど) は、続きを読めないので、オンラインに戻ってから拾う。
    const resume = () => {
      if (resumed || !navigator.onLine) {
        return;
      }
      resumed = true;
      void resumeWithNotice(t);
    };
    resume();
    window.addEventListener('online', resume);

    return () => window.removeEventListener('online', resume);
  }, [t]);

  return null;
}
