import { describe, expect, test } from 'vitest';

import { ReadWait } from './readWait';

describe('ReadWait', () => {
  test.each([
    { name: '待っていなければ、待っていない', act: () => {}, want: [false, false] },
    {
      name: '待ち終えていても、前に確認してから待ったなら、1 度だけ待ったとする',
      act: (wait: ReadWait) => {
        wait.start();
        wait.stop();
      },
      want: [true, false],
    },
    {
      // 1 回の待ちが、様子を送る間隔をまたぐとき。届いた量が 0 でも、回線のせいではない。
      name: '待ち続けている間は、確認するたびに待ったとする',
      act: (wait: ReadWait) => wait.start(),
      want: [true, true],
    },
  ])('$name', ({ act, want }) => {
    const wait = new ReadWait();
    act(wait);

    expect([wait.take(), wait.take()]).toEqual(want);
  });

  // 確認した後もしばらく待っていたので、次の確認では、まだ待ったとする。
  test('待ちながら確認した後に待ち終えたら、もう 1 度だけ待ったとする', () => {
    const wait = new ReadWait();
    wait.start();
    wait.take();
    wait.stop();

    expect([wait.take(), wait.take()]).toEqual([true, false]);
  });
});
