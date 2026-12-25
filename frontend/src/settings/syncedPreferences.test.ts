import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import {
  applyServerPreferences,
  preferenceChanged,
  registerPreferenceGaveUpListener,
  registerPreferenceUploader,
  resetSyncedPreferencesForTest,
  type PreferenceChange,
} from './syncedPreferences';

const keymap = 'kotatsu.player.keymap';
const cmAutoSkip = 'kotatsu.player.cmAutoSkip';
const volume = 'kotatsu.player.volume';

beforeEach(() => {
  vi.useFakeTimers();
  localStorage.clear();
  resetSyncedPreferencesForTest();
});

afterEach(() => {
  vi.useRealTimers();
});

// uploads は、user として、送った変更を集める送り手を置き、集めたものを返す。done は呼ばずに持っておく。
function uploads(user = 'alice') {
  const sent: PreferenceChange[][] = [];
  const done: (() => void)[] = [];
  registerPreferenceUploader((changes, finish) => {
    sent.push(changes);
    done.push(finish);
  }, user);

  return { sent, done };
}

describe('端末をまたいで同期する設定 (#1862)', () => {
  test('変えた設定を、続けて変えた分をまとめて、最後の値で送る', () => {
    const { sent } = uploads();
    localStorage.setItem(keymap, '{"a":1}');
    preferenceChanged(keymap);
    localStorage.setItem(keymap, '{"a":2}');
    preferenceChanged(keymap);
    localStorage.removeItem(cmAutoSkip);
    preferenceChanged(cmAutoSkip);
    vi.runAllTimers();

    expect(sent).toEqual([
      [
        { key: keymap, value: '{"a":2}' },
        { key: cmAutoSkip, value: null },
      ],
    ]);
  });

  test('同期しない設定は送らない', () => {
    const { sent } = uploads();
    localStorage.setItem(volume, '0.5');
    preferenceChanged(volume);
    vi.runAllTimers();

    expect(sent).toEqual([]);
  });

  test('サーバーの値を書き込んで通知し、最初はサーバーにない端末の値を送って引き継ぐ', () => {
    const { sent } = uploads();
    localStorage.setItem(keymap, 'local');
    localStorage.setItem(cmAutoSkip, 'false');
    const events: (string | null)[] = [];
    const listener = (event: StorageEvent) => events.push(event.key);
    window.addEventListener('storage', listener);

    applyServerPreferences([{ key: cmAutoSkip, value: 'true' }], localStorage);
    vi.runAllTimers();
    window.removeEventListener('storage', listener);

    expect(localStorage.getItem(cmAutoSkip)).toBe('true');
    expect(events).toEqual([cmAutoSkip]);
    expect(sent).toEqual([[{ key: keymap, value: 'local' }]]);
  });

  test('最初に揃えた後にサーバーから消えた値は、この端末でも消す', () => {
    uploads();
    applyServerPreferences([{ key: keymap, value: 'server' }], localStorage);
    applyServerPreferences([], localStorage);

    expect(localStorage.getItem(keymap)).toBeNull();
  });

  test('引き継ぎは端末ごとに 1 回だけで、開き直しても、サーバーで消した値を送り直さない', () => {
    uploads();
    applyServerPreferences([], localStorage);
    vi.runAllTimers();
    // 開き直した (保持した状態を破棄した) 後に、ほかの端末で消した値が、この端末に残っていたとする。
    resetSyncedPreferencesForTest();
    const { sent } = uploads();
    localStorage.setItem(keymap, 'stale');
    applyServerPreferences([], localStorage);
    vi.runAllTimers();

    expect(sent).toEqual([]);
    expect(localStorage.getItem(keymap)).toBeNull();
  });

  test('送っている途中の設定は、サーバーの古い値で戻さない', () => {
    const { done } = uploads();
    applyServerPreferences([{ key: keymap, value: 'old' }], localStorage);
    localStorage.setItem(keymap, 'new');
    preferenceChanged(keymap);
    // 送る前に読み直しても、送り終えるまでは、変えた値のまま。
    applyServerPreferences([{ key: keymap, value: 'old' }], localStorage);
    vi.runAllTimers();
    applyServerPreferences([{ key: keymap, value: 'old' }], localStorage);
    expect(localStorage.getItem(keymap)).toBe('new');

    for (const finish of done) {
      finish();
    }
    applyServerPreferences([{ key: keymap, value: 'new' }], localStorage);
    expect(localStorage.getItem(keymap)).toBe('new');
  });

  test('送っている途中に変えた設定は、返事が来てから送る', () => {
    const { sent, done } = uploads();
    localStorage.setItem(keymap, 'first');
    preferenceChanged(keymap);
    vi.runAllTimers();
    localStorage.setItem(keymap, 'second');
    preferenceChanged(keymap);
    vi.runAllTimers();
    // 先の返事が来るまでは、次を送らない。
    expect(sent).toEqual([[{ key: keymap, value: 'first' }]]);

    done[0]?.();
    vi.runAllTimers();
    expect(sent).toEqual([[{ key: keymap, value: 'first' }], [{ key: keymap, value: 'second' }]]);
  });
});

describe('送り終える前に閉じた設定', () => {
  // reopen は、ページを開き直す。メモリの状態だけが消え、localStorage は残る。
  const reopen = (user?: string) => {
    resetSyncedPreferencesForTest();

    return uploads(user);
  };

  test.each([
    { name: '送るのを待つ間', wait: 0 },
    { name: '返事を待つ間', wait: 1_000 },
  ])('$name に閉じて開き直しても、サーバーの古い値で戻さず、この端末の値を送る', ({ wait }) => {
    uploads();
    applyServerPreferences([{ key: keymap, value: 'old' }], localStorage);
    localStorage.setItem(keymap, 'new');
    preferenceChanged(keymap);
    vi.advanceTimersByTime(wait);

    const { sent } = reopen();
    applyServerPreferences([{ key: keymap, value: 'old' }], localStorage);
    vi.advanceTimersByTime(1_000);

    expect(localStorage.getItem(keymap)).toBe('new');
    expect(sent).toEqual([[{ key: keymap, value: 'new' }]]);
  });

  test('返事を待つ間にもう一度変えたら、先の返事が来た後に閉じても、後の値を送る', () => {
    const { done } = uploads();
    localStorage.setItem(keymap, 'first');
    preferenceChanged(keymap);
    vi.advanceTimersByTime(1_000);
    localStorage.setItem(keymap, 'second');
    preferenceChanged(keymap);
    done[0]?.();

    reopen();
    applyServerPreferences([{ key: keymap, value: 'first' }], localStorage);

    expect(localStorage.getItem(keymap)).toBe('second');
  });

  test.each([
    { name: 'ページを開き直して', login: () => reopen('bob') },
    { name: 'ページを開き直さずに', login: () => uploads('bob') },
  ])('$name 別のユーザーでログインしたら、前のユーザーの変更を送らない', ({ login }) => {
    uploads('alice');
    applyServerPreferences([], localStorage);
    localStorage.setItem(keymap, 'alice');
    preferenceChanged(keymap);

    const { sent } = login();
    applyServerPreferences([{ key: keymap, value: 'bob' }], localStorage);
    vi.advanceTimersByTime(60_000);

    expect(sent).toEqual([]);
    expect(localStorage.getItem(keymap)).toBe('bob');
  });

  test('前のユーザーの送信が、別のユーザーでログインした後に失敗しても、送り直さない', () => {
    let fail = () => {};
    registerPreferenceUploader((_changes, finish) => {
      fail = () => finish(false);
    }, 'alice');
    localStorage.setItem(keymap, 'alice');
    preferenceChanged(keymap);
    vi.advanceTimersByTime(1_000);

    const { sent } = uploads('bob');
    fail();
    vi.advanceTimersByTime(60_000);

    expect(sent).toEqual([]);
  });

  test('別のユーザーがログインした後に戻ってきても、別のユーザーの値を送らず、サーバーの値を使う', () => {
    uploads('alice');
    localStorage.setItem(keymap, 'alice');
    preferenceChanged(keymap);
    reopen('bob');
    applyServerPreferences([{ key: keymap, value: 'bob' }], localStorage);

    const { sent } = reopen('alice');
    applyServerPreferences([{ key: keymap, value: 'alice-before' }], localStorage);
    vi.advanceTimersByTime(60_000);

    expect(sent).toEqual([]);
    expect(localStorage.getItem(keymap)).toBe('alice-before');
  });

  test('前のユーザーの返事を待っている間に別のユーザーがログインしても、その設定を揃え、変更を送る', () => {
    const { done } = uploads('alice');
    localStorage.setItem(keymap, 'alice');
    preferenceChanged(keymap);
    vi.advanceTimersByTime(1_000);

    const { sent } = uploads('bob');
    applyServerPreferences([{ key: keymap, value: 'bob' }], localStorage);
    expect(localStorage.getItem(keymap)).toBe('bob');

    // 前のユーザーの返事が来なくても、来た後も、変えた設定を 1 回だけ送る。
    localStorage.setItem(keymap, 'bob-new');
    preferenceChanged(keymap);
    vi.advanceTimersByTime(1_000);
    done[0]?.();
    vi.advanceTimersByTime(1_000);
    expect(sent).toEqual([[{ key: keymap, value: 'bob-new' }]]);
  });

  test('画面を読み込む間に変えた設定も、送り終える前に閉じたら、開き直したときに送る', () => {
    localStorage.setItem(keymap, 'local');
    preferenceChanged(keymap);
    uploads();

    const { sent } = reopen();
    applyServerPreferences([{ key: keymap, value: 'server' }], localStorage);
    vi.advanceTimersByTime(1_000);

    expect(sent).toEqual([[{ key: keymap, value: 'local' }]]);
    expect(localStorage.getItem(keymap)).toBe('local');
  });

  test('送り終えてから閉じたら、開き直したときはサーバーの値を使う', () => {
    const { done } = uploads();
    localStorage.setItem(keymap, 'local');
    preferenceChanged(keymap);
    vi.advanceTimersByTime(1_000);
    done[0]?.();

    reopen();
    applyServerPreferences([{ key: keymap, value: 'other' }], localStorage);

    expect(localStorage.getItem(keymap)).toBe('other');
  });
});

describe('送れなかった設定 (#2529)', () => {
  // failOnce は、最初に送ったものを失敗にし、それより後は成功にして、送ったものを集める。
  function failOnce() {
    const sent: PreferenceChange[][] = [];
    registerPreferenceUploader((changes, finish) => {
      sent.push(changes);
      finish(sent.length > 1);
    }, 'alice');

    return sent;
  }

  test('開き直しても、サーバーの古い値で戻さず、この端末の値を送り直す', () => {
    const sent = failOnce();
    applyServerPreferences([{ key: cmAutoSkip, value: 'true' }], localStorage);
    localStorage.setItem(cmAutoSkip, 'false');
    preferenceChanged(cmAutoSkip);
    vi.advanceTimersByTime(1_000);

    // 開き直して、サーバーの古い値を読んだ。
    applyServerPreferences([{ key: cmAutoSkip, value: 'true' }], localStorage);
    vi.advanceTimersByTime(1_000);

    expect(localStorage.getItem(cmAutoSkip)).toBe('false');
    expect(sent).toEqual([
      [{ key: cmAutoSkip, value: 'false' }],
      [{ key: cmAutoSkip, value: 'false' }],
    ]);
  });

  test('開き直さなくても、少し待ってから送り直す', () => {
    const sent = failOnce();
    const gaveUp = vi.fn();
    registerPreferenceGaveUpListener(gaveUp);
    localStorage.setItem(keymap, '{"a":1}');
    preferenceChanged(keymap);
    vi.advanceTimersByTime(1_000);
    expect(sent).toHaveLength(1);

    vi.advanceTimersByTime(60_000);

    expect(sent).toEqual([
      [{ key: keymap, value: '{"a":1}' }],
      [{ key: keymap, value: '{"a":1}' }],
    ]);
    // 送り直して通れば、あきらめた通知は出さない。
    expect(gaveUp).not.toHaveBeenCalled();
  });

  test('送り直しても通らなければ、上限の回数であきらめ、サーバーの値を使う', () => {
    const sent: PreferenceChange[][] = [];
    registerPreferenceUploader((changes, finish) => {
      sent.push(changes);
      finish(false);
    }, 'alice');
    const gaveUp = vi.fn();
    registerPreferenceGaveUpListener(gaveUp);
    localStorage.setItem(keymap, 'too-long');
    preferenceChanged(keymap);
    vi.advanceTimersByTime(10 * 60_000);

    expect(sent).toHaveLength(5);
    // あきらめたときだけ、1 回通知する。
    expect(gaveUp).toHaveBeenCalledOnce();
    expect(gaveUp).toHaveBeenCalledWith([keymap]);
    applyServerPreferences([{ key: keymap, value: 'server' }], localStorage);
    expect(localStorage.getItem(keymap)).toBe('server');
  });

  test('localStorage に書けなくても、開いている間は送り直す', () => {
    const sent = failOnce();
    const setItem = Object.getOwnPropertyDescriptor(Storage.prototype, 'setItem')?.value as (
      this: Storage,
      key: string,
      value: string,
    ) => void;
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(function (
      this: Storage,
      key: string,
      value: string,
    ) {
      if (key === 'kotatsu.preferences.unsent') {
        throw new DOMException('quota', 'QuotaExceededError');
      }
      setItem.call(this, key, value);
    });
    localStorage.setItem(keymap, 'local');
    preferenceChanged(keymap);
    vi.advanceTimersByTime(61_000);

    expect(sent).toHaveLength(2);
    vi.restoreAllMocks();
  });

  test('送り直せたら、開き直したときはサーバーの値を使う', () => {
    failOnce();
    localStorage.setItem(keymap, 'local');
    preferenceChanged(keymap);
    vi.advanceTimersByTime(61_000);

    // ほかの端末で変えた値が届いた。
    applyServerPreferences([{ key: keymap, value: 'other' }], localStorage);

    expect(localStorage.getItem(keymap)).toBe('other');
  });
});
