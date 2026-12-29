import { act, renderHook } from '@testing-library/react';
import { describe, expect, test, vi } from 'vitest';

import { useAutoSavedValue, useAutoSaveField } from './AutoSaveFields';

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
  // type は、draft を打つ。まだ保存しない。
  const type = (draft: string) => {
    act(() => hook.result.current.setDraft(draft));
  };
  // settle は、保存の Promise を決め、結果を受け取らせる。
  const settle = async (save: ReturnType<typeof deferred>, ok: boolean) => {
    await act(async () => {
      save.resolve(ok);
      await save.promise;
    });
  };

  return { ...hook, onSave, enter, type, settle };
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

describe('useAutoSaveField の打っている途中の食い違い (#2553)', () => {
  // open は、ダイアログが開いているかを返す。
  const open = (modal: { props: { opened: boolean } }) => modal.props.opened;
  // resolve は、ダイアログで選ぶ。
  const resolve = (
    modal: { props: { onResolve: (choice: 'mine' | 'theirs' | 'continue') => void } },
    choice: 'mine' | 'theirs' | 'continue',
  ) => {
    modal.props.onResolve(choice);
  };

  test('打っている途中にほかで値が変わっても、打った値を残す', () => {
    const { result, rerender, type } = renderField(30, []);

    type('345');
    rerender({ value: 60 });

    expect(result.current.draft).toBe('345');
  });

  test('打っていない欄は、ほかで変わった値をすぐ入れる', () => {
    const { result, rerender } = renderField(30, []);

    rerender({ value: 60 });

    expect(result.current.draft).toBe('60');
  });

  test('保存しようとしたときに、ほかで変わっていれば、保存せずにダイアログを出す', () => {
    const { result, rerender, type, onSave } = renderField(30, []);

    type('345');
    rerender({ value: 60 });
    act(() => result.current.commit());

    expect(onSave).not.toHaveBeenCalled();
    expect(open(result.current.conflictModal)).toBe(true);
    expect(result.current.conflictModal.props).toMatchObject({ theirs: '60', mine: '345' });
  });

  test.each([
    { name: '入力した値で保存', choice: 'mine', draft: '345', saves: [[345]] },
    { name: 'ほかの値にする', choice: 'theirs', draft: '60', saves: [] },
    { name: '編集を続ける', choice: 'continue', draft: '345', saves: [] },
  ] as const)('「$name」を選ぶ', ({ choice, draft, saves }) => {
    const { result, rerender, type, onSave } = renderField(30, []);

    type('345');
    rerender({ value: 60 });
    act(() => result.current.commit());
    act(() => {
      resolve(result.current.conflictModal, choice);
    });

    expect(open(result.current.conflictModal)).toBe(false);
    expect(result.current.draft).toBe(draft);
    expect(onSave.mock.calls).toEqual(saves);
  });

  test('編集を続けた後は、もう一度保存しようとしたら、ダイアログを出さずに保存する', () => {
    const { result, rerender, type, onSave } = renderField(30, []);

    type('345');
    rerender({ value: 60 });
    act(() => result.current.commit());
    act(() => {
      resolve(result.current.conflictModal, 'continue');
    });
    act(() => result.current.commit());

    expect(onSave.mock.calls).toEqual([[345]]);
  });

  test('打った値を打ち始めたときの値に戻していれば、ほかで変わった値に合わせる', () => {
    const { result, rerender, type, onSave } = renderField(30, []);

    type('3');
    type('30');
    rerender({ value: 60 });
    act(() => result.current.commit());

    expect(onSave).not.toHaveBeenCalled();
    expect(open(result.current.conflictModal)).toBe(false);
    expect(result.current.draft).toBe('60');
  });

  test('自分の保存を読み直した値では、ダイアログを出さない', async () => {
    const first = deferred();
    const { result, rerender, type, settle, onSave } = renderField(30, [first.promise]);

    type('40');
    act(() => result.current.commit());
    type('50');
    await settle(first, true);
    rerender({ value: 40 });
    act(() => result.current.commit());

    expect(open(result.current.conflictModal)).toBe(false);
    expect(onSave.mock.calls).toEqual([[40], [50]]);
  });

  test.each([
    { name: '別の値', draft: '50' },
    { name: '保存できなかった値', draft: '40' },
  ])(
    '送った保存ができなかった後に打った$nameは、ダイアログを出さずに保存する',
    async ({ draft }) => {
      const first = deferred();
      const { result, type, settle, onSave } = renderField(30, [first.promise]);

      type('40');
      act(() => result.current.commit());
      type(draft);
      await settle(first, false);
      act(() => result.current.commit());

      expect(open(result.current.conflictModal)).toBe(false);
      expect(onSave.mock.calls).toEqual([[40], [Number(draft)]]);
    },
  );

  test('編集を続けた後に、またほかで変わったら、もう一度ダイアログを出す', () => {
    const { result, rerender, type, onSave } = renderField(30, []);

    type('345');
    rerender({ value: 60 });
    act(() => result.current.commit());
    act(() => {
      resolve(result.current.conflictModal, 'continue');
    });
    rerender({ value: 90 });
    act(() => result.current.commit());

    expect(onSave).not.toHaveBeenCalled();
    expect(result.current.conflictModal.props).toMatchObject({ opened: true, theirs: '90' });
  });

  test('ダイアログを出している間は、欄を離れても保存しない', () => {
    const { result, rerender, type, onSave } = renderField(30, []);

    type('345');
    rerender({ value: 60 });
    act(() => result.current.commit());
    act(() => result.current.commit());

    expect(onSave).not.toHaveBeenCalled();
    expect(result.current.conflictModal.props).toMatchObject({ opened: true, mine: '345' });
  });
});

describe('useAutoSavedValue', () => {
  // renderList は、一覧をまるごと置き換えて保存する項目を描く。saved は、描くたびに新しい配列で渡す。
  // onSave は、呼ばれた順に saves の Promise を返す。
  function renderList(initial: string[], saves: Promise<boolean>[]) {
    const onSave = vi.fn<(value: readonly string[]) => Promise<boolean>>(
      () => saves.shift() ?? Promise.resolve(true),
    );
    const hook = renderHook(
      ({ saved }: { saved: string[] }) =>
        useAutoSavedValue<readonly string[]>(
          [...saved],
          onSave,
          (a, b) => a.length === b.length && a.every((item) => b.includes(item)),
        ),
      { initialProps: { saved: initial } },
    );
    const shown = () => hook.result.current[0];
    // add は、画面に出ている一覧に item を足して保存する。
    const add = (item: string) => {
      act(() => hook.result.current[1]([...shown(), item]));
    };
    // receive は、読み直した一覧を受け取る。
    const receive = (saved: string[]) => hook.rerender({ saved });
    // settle は、保存の Promise を決め、結果を受け取らせる。
    const settle = async (save: ReturnType<typeof deferred>, ok: boolean) => {
      await act(async () => {
        save.resolve(ok);
        await save.promise;
      });
    };

    return { onSave, shown, add, receive, settle };
  }

  test('前の保存を読み直した値が届いても、後から変えた値を残す', async () => {
    const first = deferred();
    const { onSave, shown, add, receive, settle } = renderList(['a'], [first.promise]);

    add('b');
    add('c');
    receive(['a', 'b']);
    expect(shown()).toEqual(['a', 'b', 'c']);
    await settle(first, true);
    expect(shown()).toEqual(['a', 'b', 'c']);

    add('d');
    expect(onSave).toHaveBeenLastCalledWith(['a', 'b', 'c', 'd']);
  });

  test('前の保存が終わった後に次を変え、その後で前の保存を読み直した値が届いても、変えた値を残す', async () => {
    const first = deferred();
    const second = deferred();
    const { shown, add, receive, settle } = renderList(['a'], [first.promise, second.promise]);

    add('b');
    await settle(first, true);
    add('c');
    receive(['a', 'b']);

    expect(shown()).toEqual(['a', 'b', 'c']);
  });

  test('続けて送った保存がすべて終わった後に、前の保存を読み直した値が届いても、後から変えた値を残す', async () => {
    const first = deferred();
    const second = deferred();
    const { shown, add, receive, settle } = renderList(['a'], [first.promise, second.promise]);

    add('b');
    add('c');
    await settle(first, true);
    await settle(second, true);
    receive(['a', 'b']);
    expect(shown()).toEqual(['a', 'b', 'c']);

    // 最後の保存を読み直した値が届いた後は、同じ値でも、ほかで変わった値として出す。
    receive(['a', 'b', 'c']);
    receive(['a', 'b']);
    expect(shown()).toEqual(['a', 'b']);
  });

  test.each([
    { name: '保存が終わる前に', before: true },
    { name: '保存が終わった後に', before: false },
  ])(
    '$name、最後の保存を読み直した値が届いたら、その後は、ほかで変わった値を出す',
    async ({ before }) => {
      const first = deferred();
      const second = deferred();
      const { shown, add, receive, settle } = renderList(['a'], [first.promise, second.promise]);

      add('b');
      add('c');
      await settle(first, true);
      receive(['a', 'b']);
      if (before) {
        receive(['a', 'b', 'c']);
        await settle(second, true);
      } else {
        await settle(second, true);
        expect(shown()).toEqual(['a', 'b', 'c']);
        receive(['a', 'b', 'c']);
      }
      expect(shown()).toEqual(['a', 'b', 'c']);

      receive(['a']);
      expect(shown()).toEqual(['a']);
    },
  );

  test('後の保存ができなければ、前の保存で保存した値に戻す', async () => {
    const first = deferred();
    const second = deferred();
    const { shown, add, receive, settle } = renderList(['a'], [first.promise, second.promise]);

    add('b');
    add('c');
    receive(['a', 'b']);
    await settle(first, true);
    await settle(second, false);

    expect(shown()).toEqual(['a', 'b']);
  });

  test('前の保存ができなくても、後から変えた値を残し、それも保存できなければ、保存してある値に戻す', async () => {
    const first = deferred();
    const second = deferred();
    const { shown, add, settle } = renderList(['a'], [first.promise, second.promise]);

    add('b');
    add('c');
    await settle(first, false);
    expect(shown()).toEqual(['a', 'b', 'c']);

    await settle(second, false);
    expect(shown()).toEqual(['a']);
  });

  test('保存の途中に、送っていない値が届いたら、ほかで変わった値として出す', () => {
    const { shown, add, receive } = renderList(['a'], [deferred().promise]);

    add('b');
    receive(['z']);

    expect(shown()).toEqual(['z']);
  });

  test('切り替えて元に戻したら、前の保存を読み直した値が届いても、元の値を出す', async () => {
    const first = deferred();
    const second = deferred();
    const saves = [first.promise, second.promise];
    const { result, rerender } = renderHook(
      ({ saved }: { saved: boolean }) =>
        useAutoSavedValue(saved, () => saves.shift() ?? Promise.resolve(true)),
      { initialProps: { saved: false } },
    );

    act(() => result.current[1](true));
    act(() => result.current[1](false));
    rerender({ saved: true });
    expect(result.current[0]).toBe(false);

    await act(async () => {
      first.resolve(true);
      second.resolve(true);
      await second.promise;
    });
    rerender({ saved: false });
    expect(result.current[0]).toBe(false);
    rerender({ saved: true });
    expect(result.current[0]).toBe(true);
  });
});
