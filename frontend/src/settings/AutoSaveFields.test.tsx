import { act, renderHook } from '@testing-library/react';
import { describe, expect, test, vi } from 'vitest';

import { useAutoSaveField } from './AutoSaveFields';

// deferred は、保存の結果を、テストの中で決めて返す Promise を作る。
function deferred() {
  let resolve: (ok: boolean) => void = () => {};
  const promise = new Promise<boolean>((r) => {
    resolve = r;
  });

  return { promise, resolve };
}

// renderField は、数を文字で打つ欄を描く。onSave は、呼ばれた順に saves の Promise を返す。
function renderField(initial: number, saves: Promise<boolean>[]) {
  const onSave = vi.fn<(value: number) => Promise<boolean>>(
    () => saves.shift() ?? Promise.resolve(true),
  );
  const hook = renderHook(
    ({ value }: { value: number }) =>
      useAutoSaveField<number, string>({
        value,
        toDraft: (saved) => String(saved),
        parse: (draft) => ({ value: Number(draft) }),
        onSave,
      }),
    { initialProps: { value: initial } },
  );

  // enter は、draft を打って欄を離れる。
  const enter = (draft: string) => {
    act(() => hook.result.current.commit(draft));
  };
  // settle は、保存の Promise を決め、結果を受け取らせる。
  const settle = async (save: ReturnType<typeof deferred>, ok: boolean) => {
    await act(async () => {
      save.resolve(ok);
      await save.promise;
    });
  };

  return { ...hook, onSave, enter, settle };
}

// i18n を読み込まないので、文はキーのまま返る。
describe('useAutoSaveField', () => {
  test('保存できなかったら、欄の下に出し、ほかの値が届くまで残す (#2530)', async () => {
    const first = deferred();
    const { result, enter, settle } = renderField(10, [first.promise]);

    enter('20');
    expect(result.current.error).toBeUndefined();
    await settle(first, false);

    expect(result.current.draft).toBe('20');
    expect(result.current.error).toBe('settings.autosave.failed');
  });

  test.each([
    { name: '保存し直せたら', draft: '30', ok: true, want: undefined },
    { name: '保存し直せなければ', draft: '30', ok: false, want: 'settings.autosave.failed' },
  ])('$name、欄の下の表示を変える (#2530)', async ({ draft, ok, want }) => {
    const first = deferred();
    const second = deferred();
    const { result, enter, settle } = renderField(10, [first.promise, second.promise]);

    enter('20');
    await settle(first, false);
    enter(draft);
    // 保存し直している途中は出さない。
    expect(result.current.error).toBeUndefined();
    await settle(second, ok);

    expect(result.current.error).toBe(want);
  });

  test('保存してある値に戻したら、欄の下の表示を消す (#2530)', async () => {
    const first = deferred();
    const { result, onSave, enter, settle } = renderField(10, [first.promise]);

    enter('20');
    await settle(first, false);
    enter('10');

    expect(onSave.mock.calls).toEqual([[20]]);
    expect(result.current.error).toBeUndefined();
  });

  test('先に送った保存ができなくても、後から送った保存の結果を待つ (#2530)', async () => {
    const first = deferred();
    const second = deferred();
    const { result, enter, settle } = renderField(10, [first.promise, second.promise]);

    enter('20');
    enter('30');
    await settle(first, false);
    expect(result.current.error).toBeUndefined();

    await settle(second, true);
    expect(result.current.error).toBeUndefined();
  });

  test('保存してある値がほかから変わったら、欄の下の表示を消す (#2530)', async () => {
    const first = deferred();
    const { result, rerender, enter, settle } = renderField(10, [first.promise]);

    enter('20');
    await settle(first, false);
    rerender({ value: 40 });

    expect(result.current.draft).toBe('40');
    expect(result.current.error).toBeUndefined();
  });

  test('保存の途中に元の値へ戻したら、戻した値も保存する (#2336)', async () => {
    const first = deferred();
    const second = deferred();
    const { onSave, enter, settle } = renderField(10, [first.promise, second.promise]);

    enter('20');
    enter('10');
    await settle(first, true);
    await settle(second, true);

    expect(onSave.mock.calls).toEqual([[20], [10]]);
  });

  test('前の保存を読み直した値は、後から打って送った値を上書きしない (#2336)', async () => {
    const first = deferred();
    const second = deferred();
    const { result, rerender, enter, settle } = renderField(10, [first.promise, second.promise]);

    enter('20');
    enter('10');
    await settle(first, true);
    // 1 つ目の保存を読み直した値が 2 つ目の保存より先に届く。
    rerender({ value: 20 });
    expect(result.current.draft).toBe('10');

    await settle(second, true);
    rerender({ value: 10 });
    expect(result.current.draft).toBe('10');
  });

  test('同じ値を間を置いて 2 回送ったとき、1 回目の保存を読み直した値の後に届いた値も、入力を上書きしない (#2336)', async () => {
    const first = deferred();
    const second = deferred();
    const third = deferred();
    const { result, rerender, enter, settle } = renderField(10, [
      first.promise,
      second.promise,
      third.promise,
    ]);

    enter('20');
    enter('10');
    enter('20');
    await settle(first, true);
    rerender({ value: 20 });
    await settle(second, true);
    rerender({ value: 10 });
    expect(result.current.draft).toBe('20');

    // 3 つ目の保存ができなくても、打った値を残す。
    await settle(third, false);
    expect(result.current.draft).toBe('20');
  });

  test('保存した値を読み直す前に元の値へ戻しても、戻した値を保存する (#2336)', async () => {
    const first = deferred();
    const { onSave, enter, settle } = renderField(10, [first.promise]);

    enter('20');
    // 保存できたが、読み直した値はまだ届いていない。
    await settle(first, true);
    enter('10');

    expect(onSave.mock.calls).toEqual([[20], [10]]);
  });

  test.each([
    {
      name: '保存した値が届いた後',
      reached: [20],
    },
    {
      name: '続けて送った保存の読み直しが 1 つにまとまり、保存してある値が変わらなかった後',
      reached: [],
    },
  ])('$name に、ほかの端末で変えた値が届いたら、入力をそれに合わせる', async ({ reached }) => {
    const first = deferred();
    const second = deferred();
    const { result, rerender, enter, settle } = renderField(10, [first.promise, second.promise]);

    enter('20');
    if (reached.length === 0) {
      enter('10');
    }
    await settle(first, true);
    await settle(second, true);
    for (const value of reached) {
      rerender({ value });
    }
    rerender({ value: 30 });

    expect(result.current.draft).toBe('30');
  });

  test.each([
    { name: '値を変えずに欄を離れたら', drafts: ['10'], want: [] },
    { name: 'Enter の後に同じ値で欄を離れたら', drafts: ['20', '20'], want: [[20]] },
  ])('$name、重ねて送らない', ({ drafts, want }) => {
    const { onSave, enter } = renderField(10, [deferred().promise]);

    for (const draft of drafts) {
      enter(draft);
    }

    expect(onSave.mock.calls).toEqual(want);
  });

  test('保存できなかったら、打った値を残し、同じ値をもう一度送れる', async () => {
    const first = deferred();
    const { result, onSave, enter, settle } = renderField(10, [first.promise]);

    enter('20');
    await settle(first, false);
    expect(result.current.draft).toBe('20');
    enter('20');

    expect(onSave.mock.calls).toEqual([[20], [20]]);
  });
});
