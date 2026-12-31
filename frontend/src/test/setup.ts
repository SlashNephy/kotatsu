import { cleanNotifications } from '@mantine/notifications';
import { configure } from '@testing-library/react';
import { afterEach } from 'vitest';

// 設定を保存したときの通知 (#1740) などは、モジュールのストアに残るので、テストごとに消す。
afterEach(() => cleanNotifications());

// jsdom にない、Mantine が使うブラウザの API を補う (Mantine の Vitest の手順)。

// matchMedia は、どのメディアクエリにも一致しない (OS のテーマはライト) として振る舞う。
Object.defineProperty(window, 'matchMedia', {
  writable: true,
  value: (query: string): MediaQueryList => ({
    matches: false,
    media: query,
    onchange: null,
    addListener: () => undefined,
    removeListener: () => undefined,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
    dispatchEvent: () => false,
  }),
});

class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}
window.ResizeObserver = ResizeObserverStub;

// 画面の言語はブラウザの言語の設定で選ぶ (#831)。jsdom は英語なので、日本語の文言を検証するテストのために日本語にする。
Object.defineProperty(navigator, 'languages', { configurable: true, value: ['ja-JP'] });

// jsdom の要素には scrollIntoView がない。Mantine の Combobox は、開いた選択肢を見える位置へ動かすときに呼ぶ。
if (!('scrollIntoView' in Element.prototype)) {
  Object.defineProperty(Element.prototype, 'scrollIntoView', {
    writable: true,
    value: () => undefined,
  });
}

// findBy と waitFor の待ち時間。本物のルーターとデモのデータで画面を描くテストは、並べて走らせて重いと、既定の 1 秒を超えることがある。
// 負荷をかけて繰り返し流すとき (scripts/repeat_changed_tests.py) は、遅いだけのテストを失敗にしないように、環境変数でさらに延ばす。
configure({ asyncUtilTimeout: Number(import.meta.env['VITE_TEST_ASYNC_TIMEOUT'] ?? 5_000) });
