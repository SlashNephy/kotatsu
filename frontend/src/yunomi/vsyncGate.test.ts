import { afterEach, describe, expect, test } from 'vitest';

import { VsyncGate } from './vsyncGate';

const gates: VsyncGate[] = [];
function gateOf(handled: number[]): VsyncGate {
  const gate = new VsyncGate((time) => handled.push(time));
  gates.push(gate);

  return gate;
}

// settle は、届いているメッセージがすべて処理されるまで待つ。
const settle = () => new Promise((resolve) => setTimeout(resolve, 20));

afterEach(() => {
  for (const gate of gates.splice(0)) {
    gate.close();
  }
});

describe('VsyncGate', () => {
  test('溜まっていた切り替わりは、最後の 1 つだけを処理する', async () => {
    const handled: number[] = [];
    // worker が描いている間に届いた通知は、描き終えてから続けて受け取る。
    const { port1, port2 } = new MessageChannel();
    const gate = gateOf(handled);
    port1.onmessage = (event: MessageEvent<number>) => gate.push(event.data);
    for (let i = 1; i <= 36; i++) {
      port2.postMessage(i);
    }
    await settle();
    port1.close();

    expect(handled).toEqual([36]);
  });

  test('間を空けて届いた切り替わりは、どれも処理する', async () => {
    const handled: number[] = [];
    const gate = gateOf(handled);
    for (const time of [1, 2, 3]) {
      gate.push(time);
      await settle();
    }

    expect(handled).toEqual([1, 2, 3]);
  });

  test('clear の前に届いた切り替わりは処理せず、後に届いたものは処理する', async () => {
    const handled: number[] = [];
    const gate = gateOf(handled);
    gate.push(1);
    gate.clear();
    await settle();
    expect(handled).toEqual([]);

    gate.push(2);
    await settle();
    expect(handled).toEqual([2]);
  });

  test('clear のすぐ後に届いた切り替わりは、1 回だけ処理する', async () => {
    const handled: number[] = [];
    const gate = gateOf(handled);
    gate.push(1);
    gate.clear();
    gate.push(2);
    await settle();

    expect(handled).toEqual([2]);
  });
});
