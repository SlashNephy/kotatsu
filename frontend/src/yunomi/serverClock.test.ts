import { expect, test } from 'vitest';

import { clockOffset } from './serverClock';

// 往復の真ん中で tenban が答えたとみなし、tenban の時計から端末の時計を引いた量を出すことを確認する (#2665)。
test('往復の真ん中の時刻で、tenban の時計とのずれを出す', () => {
  // 端末の 1_000 に送り、1_200 に届いた。tenban は 6_100 と答えた。
  expect(clockOffset(1_000, 1_200, 6_100)).toBe(5_000);
});
