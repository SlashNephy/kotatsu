import { defineConfig, devices } from '@playwright/test';

// ビルドした Storybook を開き、長い文字列で部品がはみ出さず、中の要素が重ならないことを検査する (#2967)。基準の画像は使わず、要素の大きさと位置だけを見る。
// play の関数を持つ Story もすべて開き、play を最後まで実行できることを検査する。
// mise run //frontend:storybook:layout で流す。
export default defineConfig({
  testDir: './e2e/storybook',
  // 画面を見るだけで互いに影響しないので、並べて流す。
  fullyParallel: true,
  forbidOnly: process.env['CI'] !== undefined,
  reporter: 'list',
  use: {
    ...devices['Desktop Chrome'],
    baseURL: 'http://127.0.0.1:4175',
    trace: 'retain-on-failure',
    locale: 'ja-JP',
    timezoneId: 'Asia/Tokyo',
    // 手元にある Chromium を使うときに指定する。
    launchOptions: { executablePath: process.env['KOTATSU_E2E_CHROMIUM'] },
  },
  webServer: {
    command:
      'pnpm exec vp preview --outDir storybook-static --host 127.0.0.1 --port 4175 --strictPort',
    url: 'http://127.0.0.1:4175/index.json',
    reuseExistingServer: process.env['CI'] === undefined,
  },
});
