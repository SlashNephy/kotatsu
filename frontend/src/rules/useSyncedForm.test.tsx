import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { useSyncedForm } from './useSyncedForm';

type Form = { name: string; minutes: string };

const same = (a: Form, b: Form) => a.name === b.name && a.minutes === b.minutes;

function setup(initial: Form) {
  return renderHook(({ initial }: { initial: Form }) => useSyncedForm(initial, same), {
    initialProps: { initial },
  });
}

afterEach(() => {
  cleanup();
});

describe('useSyncedForm', () => {
  test('触っていない間は、新しい値が届いたら入れ直す', () => {
    // ストアにある古い値で描いた後に、サーバーから新しい値が届く (#533)。
    const { result, rerender } = setup({ name: 'ルール', minutes: '' });

    rerender({ initial: { name: 'ルール', minutes: '15' } });

    expect(result.current.form).toEqual({ name: 'ルール', minutes: '15' });
    expect(result.current.outdated).toBe(false);
  });

  test('触った後に違う値が届いたら、入力を残して伝え、読み込み直せる', () => {
    const { result, rerender } = setup({ name: 'ルール', minutes: '' });
    act(() => result.current.set({ name: '変えた名前' }));

    rerender({ initial: { name: 'ルール', minutes: '15' } });

    expect(result.current.form).toEqual({ name: '変えた名前', minutes: '' });
    expect(result.current.outdated).toBe(true);

    act(() => result.current.reload());

    expect(result.current.form).toEqual({ name: 'ルール', minutes: '15' });
    expect(result.current.outdated).toBe(false);
  });

  test('保存して、入力と同じ値が届いたら、触っていない状態に戻る', () => {
    const { result, rerender } = setup({ name: 'ルール', minutes: '' });
    act(() => result.current.set({ minutes: '15' }));

    // 保存の結果で、ストアが入力と同じ値になる。
    rerender({ initial: { name: 'ルール', minutes: '15' } });
    expect(result.current.outdated).toBe(false);

    // その後に届いた新しい値は、入れ直す。
    rerender({ initial: { name: '新しい名前', minutes: '15' } });
    expect(result.current.form).toEqual({ name: '新しい名前', minutes: '15' });
    expect(result.current.outdated).toBe(false);
  });

  test.each([
    { name: '触っていなければ、保存していない入力はない', patch: null, want: false },
    { name: '入力を変えたら、保存していない入力がある', patch: { name: '変えた名前' }, want: true },
    {
      name: '変えた後に元の値へ戻したら、保存していない入力はない',
      patch: { name: 'ルール' },
      want: false,
    },
  ])('$name (#2531)', ({ patch, want }) => {
    const { result } = setup({ name: 'ルール', minutes: '' });
    if (patch !== null) {
      act(() => result.current.set({ name: '途中の名前' }));
      act(() => result.current.set(patch));
    }

    expect(result.current.dirty).toBe(want);
  });

  test('保存して、入力と同じ値が届いたら、保存していない入力はない (#2531)', () => {
    const { result, rerender } = setup({ name: 'ルール', minutes: '' });
    act(() => result.current.set({ minutes: '15' }));
    expect(result.current.dirty).toBe(true);

    rerender({ initial: { name: 'ルール', minutes: '15' } });

    expect(result.current.dirty).toBe(false);
  });

  test('送った値が届いたら、待つ間に続けた入力を残し、サーバーの値が変わったとはみなさない', () => {
    const { result, rerender } = setup({ name: 'ルール', minutes: '' });
    act(() => result.current.set({ name: '送った名前' }));
    act(() => result.current.markSent());
    act(() => result.current.set({ name: '続けた名前' }));

    rerender({ initial: { name: '送った名前', minutes: '' } });

    expect(result.current.form).toEqual({ name: '続けた名前', minutes: '' });
    expect(result.current.outdated).toBe(false);
    expect(result.current.dirty).toBe(true);

    // その後に、送っていない値が届いたら伝える。
    rerender({ initial: { name: 'ほかの人が付けた名前', minutes: '' } });
    expect(result.current.outdated).toBe(true);
  });

  test.each([
    {
      name: '送った値が届いた後',
      settle: ({ rerender }: ReturnType<typeof setup>) =>
        rerender({ initial: { name: '送った名前', minutes: '' } }),
    },
    {
      name: '保存に失敗した後',
      settle: ({ result }: ReturnType<typeof setup>) => act(() => result.current.forgetSent()),
    },
    {
      name: '読み込み直した後',
      settle: ({ result }: ReturnType<typeof setup>) => {
        act(() => result.current.reload());
        act(() => result.current.set({ name: '続けた名前' }));
      },
    },
  ])('$name に、ほかの人が送った値と同じ値に変えたら伝える', ({ settle }) => {
    const hook = setup({ name: 'ルール', minutes: '' });
    act(() => hook.result.current.set({ name: '送った名前' }));
    act(() => hook.result.current.markSent());
    act(() => hook.result.current.set({ name: '続けた名前' }));
    settle(hook);

    hook.rerender({ initial: { name: 'ほかの人が付けた名前', minutes: '' } });
    hook.rerender({ initial: { name: '送った名前', minutes: '' } });

    expect(hook.result.current.outdated).toBe(true);
  });
});
