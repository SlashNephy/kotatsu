import { useEffect, useInsertionEffect, useRef } from 'react';

import { channelDigits } from './channels';
import { isTextEntry, listenKeyDown, shortcutFor, useKeymap } from './shortcuts';

// channelDigitTimeoutMs は、数字キーで局を選ぶときに、次の数字を待つ時間 (#2923)。過ぎたら、入力した番号で局を選ぶ。
export const channelDigitTimeoutMs = 1_000;

// useChannelNumberKeys は、ライブ視聴で、テレビのリモコンと同じく、数字キーで局を選べるようにする (#2923)。
// 入力している番号で onInput を、入力を終えた番号で onSelect を呼ぶ。enabled でない間 (データ放送を出している間、
// 小さなプレイヤーで描いている間) は、何もしない。この端末の割り当て (#810) で数字キーを操作に割り当てていれば、そちらに譲る。
// pipWindow は、プレイヤーを移した別のウィンドウ (Document Picture-in-Picture)。そのウィンドウに来たキーも受ける (#2395)。
export function useChannelNumberKeys({
  enabled,
  terrestrial,
  onInput,
  onSelect,
  pipWindow = null,
  resetKey,
}: {
  enabled: boolean;
  // resetKey は、見ている局。変わったら、入力の途中の番号を破棄する。
  resetKey: string;
  terrestrial: boolean;
  onInput: (digits: string) => void;
  onSelect: (number: number) => void;
  pipWindow?: Window | null;
}): void {
  const [keymap] = useKeymap();
  const latest = useRef({ terrestrial, onInput, onSelect, keymap });
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    latest.current = { terrestrial, onInput, onSelect, keymap };
  });

  useEffect(() => {
    if (!enabled) {
      return;
    }
    let digits = '';
    let timer: ReturnType<typeof setTimeout> | undefined;
    const flush = () => {
      clearTimeout(timer);
      timer = undefined;
      const value = digits;
      digits = '';
      if (value !== '') {
        latest.current.onSelect(Number(value));
      }
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (
        !/^[0-9]$/.test(event.key) ||
        event.altKey ||
        event.ctrlKey ||
        event.metaKey ||
        event.repeat ||
        event.defaultPrevented ||
        isTextEntry(event.target) ||
        shortcutFor(event, latest.current.keymap) !== null
      ) {
        return;
      }
      event.preventDefault();
      clearTimeout(timer);
      const next = channelDigits(digits, event.key, latest.current.terrestrial);
      digits = next.digits;
      latest.current.onInput(digits);
      if (next.complete) {
        flush();

        return;
      }
      timer = setTimeout(flush, channelDigitTimeoutMs);
    };
    const remove = listenKeyDown(pipWindow, onKeyDown);

    return () => {
      remove();
      clearTimeout(timer);
    };
    // 局か種別が変わったら、入力の途中の番号を破棄し、待つのをやめる。前の局の番号のまま選ばないためである。
  }, [enabled, pipWindow, terrestrial, resetKey]);
}
