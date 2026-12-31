import { execFile } from 'node:child_process';

import { expect, test } from 'vitest';

// CI が不安定なテストを見つけることを確認するための、マージしないテスト。
test('flaky', async () => {
  let done = false;
  execFile(process.execPath, ['-e', ''], () => {
    done = true;
  });
  await new Promise((resolve) => setTimeout(resolve, 150));
  expect(done).toBe(true);
});
