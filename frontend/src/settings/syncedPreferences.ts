// 端末に保存する設定のうち、端末をまたいで同期するものを、サーバーと揃える (#1862、設計書 9.1)。
// 各設定は、今までどおり localStorage を読み書きし、ここが localStorage とサーバーの間をコピーする。
// - 画面を開いたら、サーバーの値を localStorage にコピーし、storage イベントで各設定に通知する。
// - 設定を変えたら (preferenceChanged)、少し待ってまとめてサーバーへ送る。
// - サーバーにまだないキーは、この端末で初めて揃えるときだけ、この端末の値を送って引き継ぐ。
// 機器や回線によって変わる設定 (音量、画質、拡大など) と、端末で見ていた位置は、端末ごとに保存するので入れない。

// syncedPreferenceKeys は、同期するキー。サーバーの backend/internal/web/graph/preferences.go と同じものにする。
export const syncedPreferenceKeys: ReadonlySet<string> = new Set([
  'kotatsu.appIcon',
  'kotatsu.anime.streamingServices',
  'kotatsu.capture.fileNameTemplate',
  'kotatsu.guide.appearance',
  'kotatsu.guide.extendedHours',
  'kotatsu.player.audioLanguage',
  'kotatsu.player.autoPictureInPicture',
  'kotatsu.player.autoPlayNext',
  'kotatsu.player.cmAutoSkip',
  'kotatsu.player.commentOffsetMs',
  'kotatsu.player.gamepadMap',
  'kotatsu.player.keymap',
  'kotatsu.player.miniPlayer',
  'kotatsu.player.mouseActions',
  'kotatsu.player.panelTab',
  'kotatsu.player.resetAudioDelayOnChannelChange',
  'kotatsu.player.swipeControls',
  'kotatsu.rules.collapsedGroups',
]);

// PreferenceChange は、サーバーへ送る変更。value が null なら、サーバーの値を消す。
export type PreferenceChange = { key: string; value: string | null };

// Uploader は、変更をサーバーへ送り、終わったら (失敗しても) done を呼ぶ。送れなかったら done(false) を呼ぶ。
export type Uploader = (changes: PreferenceChange[], done: (ok?: boolean) => void) => void;

// uploadDelayMs は、変えてから送るまで待つ時間。続けて変えたものを 1 回で送る。
const uploadDelayMs = 300;
// retryDelayMs は、送れなかった設定を送り直すまで待つ時間 (#2529)。続けて失敗しても、問い合わせを重ねすぎない。
const retryDelayMs = 30_000;
// unsentKey は、まだ送り終えていない設定のキーを保存するキー (#2529)。送り終える前に閉じたり、送れなかったりしたときに、
// 開き直してもサーバーの古い値でこの端末の値を戻さず、送り直す。値は、キーと、送れなかった回数の組に、
// 変えたユーザーの ID (userField) を足したもの。同じ端末で別のユーザーがログインしたときに、前のユーザーの変更を送らないためである。
const unsentKey = 'kotatsu.preferences.unsent';
const userField = 'user';
// maxAttempts は、送り直す回数の上限。サーバーが受け付けない値 (長すぎるなど) を、いつまでも送り続けないようにする。
const maxAttempts = 5;
// unsentInMemory は、localStorage に書けなかったときの、送り終えていない設定。書けなくても、開いている間は送り直す。
const unsentInMemory = new Map<string, number>();
let retryTimer: ReturnType<typeof setTimeout> | null = null;
// gaveUpListener は、送り直しても送れずにあきらめた設定のキーを受け取る (#2529)。利用者に通知するのに使う。
let gaveUpListener: ((keys: string[]) => void) | null = null;

let uploader: Uploader | null = null;
// owner は、最後に送り手を置いたユーザーの ID。
let owner: string | null = null;
// session は、ユーザーが替わるたびに増やす番号。前のユーザーが送った変更の返事を、無視するために使う。
let session = 0;
// pending は、まだ送っていない変更のキー。inFlight は、送って返事を待っているキー。
// どちらのキーも、サーバーから読み直した値で上書きしない。古い値で、変えたばかりの値を戻さないためである。
const pending = new Set<string>();
const inFlight = new Set<string>();
let timer: ReturnType<typeof setTimeout> | null = null;
// sending は、送って返事を待っているかどうか。送るのは一度に 1 回だけにし、返事が来てから次を送る。
// 重ねて送ると、先の返事で inFlight のマークが早く外れたり、サーバーに着く順が入れ替わったりするからである。
let sending = false;

// takenOverKey は、この端末の設定をサーバーへ引き継いだことを保存するキー。引き継ぎは端末ごとに 1 回だけにする。
// 開くたびに引き継ぐと、ほかの端末で消した (既定に戻した) 設定を、この端末が開いたときに送り直してしまうからである。
const takenOverKey = 'kotatsu.preferences.takenOver';

function read(storage: Pick<Storage, 'getItem'> | null, key: string): string | null {
  try {
    return storage?.getItem(key) ?? null;
  } catch {
    return null;
  }
}

function localStorageOrNull(): Storage | null {
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

// readUnsent は、owner の、送り終えていない設定と、送れなかった回数を返す。保存したものと、開いている間に持っているものを合わせる。
function readUnsent(storage: Pick<Storage, 'getItem'> | null): Map<string, number> {
  const unsent = new Map<string, number>();
  try {
    const value: unknown = JSON.parse(read(storage, unsentKey) ?? '{}');
    if (
      typeof value === 'object' &&
      value !== null &&
      !Array.isArray(value) &&
      // ユーザーを記録していないのは、前のバージョンで書いたもの。
      (!(userField in value) || value[userField] === owner)
    ) {
      for (const [key, attempts] of Object.entries(value)) {
        if (typeof attempts === 'number') {
          unsent.set(key, attempts);
        }
      }
    }
  } catch {
    // 読めなければ、開いている間に持っているものだけを使う。
  }
  for (const [key, attempts] of unsentInMemory) {
    unsent.set(key, Math.max(attempts, unsent.get(key) ?? 0));
  }

  return unsent;
}

function writeUnsent(
  storage: Pick<Storage, 'setItem' | 'removeItem'> | null,
  unsent: Map<string, number>,
): void {
  unsentInMemory.clear();
  try {
    if (storage !== null) {
      if (unsent.size === 0) {
        storage.removeItem(unsentKey);
      } else {
        storage.setItem(
          unsentKey,
          JSON.stringify({ ...Object.fromEntries(unsent), [userField]: owner }),
        );
      }

      // 書けたときは、メモリには置かない。ほかのタブが送り終えて外した設定を、このタブに残さないためである。
      return;
    }
  } catch {
    // 下で、メモリに置く。
  }
  // 書けなければ、開き直したときにサーバーの値で戻る。この端末で開いている間は、送り直す。
  for (const [key, attempts] of unsent) {
    unsentInMemory.set(key, attempts);
  }
}

// rememberUnsent は、設定 keys を、送り終えていない設定として記録する。
function rememberUnsent(keys: Iterable<string>): void {
  const storage = localStorageOrNull();
  const unsent = readUnsent(storage);
  const added = [...keys].filter((key) => !unsent.has(key));
  if (added.length === 0) {
    return;
  }
  for (const key of added) {
    unsent.set(key, 0);
  }
  writeUnsent(storage, unsent);
}

// forgetPreviousUser は、前のユーザーの、送り終えていない変更を破棄する。端末の値は、これからログインしたユーザーの値に替わるので、
// 記録を残すと、前のユーザーがまたログインしたときに、別のユーザーの値を送ってしまう。
function forgetPreviousUser(user: string): void {
  if (owner !== null && owner !== user) {
    session++;
    pending.clear();
    inFlight.clear();
    unsentInMemory.clear();
    sending = false;
    if (retryTimer !== null) {
      clearTimeout(retryTimer);
      retryTimer = null;
    }
  }
  const storage = localStorageOrNull();
  try {
    const recorded: unknown = JSON.parse(read(storage, unsentKey) ?? '{}');
    if (
      typeof recorded === 'object' &&
      recorded !== null &&
      userField in recorded &&
      recorded[userField] !== user
    ) {
      storage?.removeItem(unsentKey);
    }
  } catch {
    // 読めない記録は、readUnsent も使わない。
  }
}

function schedule(): void {
  if (uploader === null || timer !== null || sending || pending.size === 0) {
    return;
  }
  timer = setTimeout(flush, uploadDelayMs);
}

function flush(): void {
  timer = null;
  const send = uploader;
  if (send === null || pending.size === 0) {
    return;
  }
  const storage = localStorageOrNull();
  const sent = session;
  const keys = [...pending];
  pending.clear();
  for (const key of keys) {
    inFlight.add(key);
  }
  sending = true;
  send(
    keys.map((key) => ({ key, value: read(storage, key) })),
    (ok = true) => {
      if (session !== sent) {
        // 返事を待つ間に、別のユーザーがログインした。前のユーザーの変更は、送り直さない。
        return;
      }
      for (const key of keys) {
        inFlight.delete(key);
      }
      sending = false;
      // 送れなかった設定は、保存しておき、少し待ってから送り直す (#2529)。送れたら、保存から外す。
      // 送り直しても通らないまま上限に達したら、あきらめて外す。
      const unsent = readUnsent(storage);
      const gaveUp: string[] = [];
      for (const key of keys) {
        const attempts = (unsent.get(key) ?? 0) + 1;
        if (pending.has(key)) {
          // 返事を待つ間にまた変えたので、まだ送り終えていない。
          unsent.set(key, 0);
        } else if (ok) {
          unsent.delete(key);
        } else if (attempts >= maxAttempts) {
          unsent.delete(key);
          gaveUp.push(key);
        } else {
          unsent.set(key, attempts);
        }
      }
      writeUnsent(storage, unsent);
      if (gaveUp.length > 0) {
        gaveUpListener?.(gaveUp);
      }
      if (!ok && unsent.size > 0 && retryTimer === null) {
        retryTimer = setTimeout(() => {
          retryTimer = null;
          for (const key of readUnsent(localStorageOrNull()).keys()) {
            preferenceChanged(key);
          }
        }, retryDelayMs);
      }
      // 待っている間に変えた設定を送る。
      schedule();
    },
  );
}

// preferenceChanged は、設定 key を localStorage に書いた (消した) ことを通知する。同期するキーなら、サーバーへ送る。
// 送るのは、送るときの localStorage の値なので、続けて変えれば最後の値だけを送る。
export function preferenceChanged(key: string): void {
  if (!syncedPreferenceKeys.has(key)) {
    return;
  }
  pending.add(key);
  // 送り終える前に閉じても、開き直したときに送れるようにする。ログインしていなければ、だれの変更か分からないので、
  // ログインしてから記録する。
  if (uploader !== null) {
    rememberUnsent([key]);
  }
  schedule();
}

// registerPreferenceGaveUpListener は、送り直しても送れずにあきらめた設定を受け取る関数を置き、外すための関数を返す (#2529)。
export function registerPreferenceGaveUpListener(next: (keys: string[]) => void): () => void {
  gaveUpListener = next;

  return () => {
    if (gaveUpListener === next) {
      gaveUpListener = null;
    }
  };
}

// registerPreferenceUploader は、ユーザー user の設定をサーバーへ送る関数を置く。ログインしている間だけ置き、外すための関数を返す。
// 前と違うユーザーなら、前のユーザーがまだ送っていない変更は破棄する。
export function registerPreferenceUploader(next: Uploader, user: string): () => void {
  forgetPreviousUser(user);
  owner = user;
  uploader = next;
  rememberUnsent(pending);
  schedule();

  return () => {
    if (uploader === next) {
      uploader = null;
    }
  };
}

// applyServerPreferences は、サーバーの値 preferences を storage にコピーし、変えたキーを storage イベントで通知する。
// この端末で初めて揃えるときは、サーバーになく、この端末にある値を送って引き継ぐ。それ以外のときにサーバーにない値は、この端末でも消す。
// サーバーにある値は、初めて揃えるときもサーバーの値を使う。先に揃えた端末の値が、ほかの端末に写る。
export function applyServerPreferences(
  preferences: readonly { key: string; value: string }[],
  storage: Pick<Storage, 'getItem' | 'setItem' | 'removeItem'> | null,
): void {
  const server = new Map(preferences.map(({ key, value }) => [key, value]));
  const first = read(storage, takenOverKey) === null;
  // 前に送り終えていない設定は、サーバーの古い値で戻さず、この端末の値を送り直す (#2529)。
  const unsent = readUnsent(storage);
  try {
    storage?.setItem(takenOverKey, 'true');
  } catch {
    // 書けなければ、次に開いたときも引き継ぐ。サーバーにある値は上書きしないので、害は小さい。
  }
  for (const key of syncedPreferenceKeys) {
    if (pending.has(key) || inFlight.has(key)) {
      continue;
    }
    if (unsent.has(key)) {
      preferenceChanged(key);
      continue;
    }
    const local = read(storage, key);
    const remote = server.get(key) ?? null;
    if (local === remote) {
      continue;
    }
    if (remote === null && first) {
      preferenceChanged(key);
      continue;
    }
    try {
      if (remote === null) {
        storage?.removeItem(key);
      } else {
        storage?.setItem(key, remote);
      }
    } catch {
      // 書けなければ、この端末では前の値のまま使う。
      continue;
    }
    window.dispatchEvent(new StorageEvent('storage', { key, newValue: remote }));
  }
}

// resetSyncedPreferencesForTest は、テストのために、保持している状態を破棄する。
export function resetSyncedPreferencesForTest(): void {
  uploader = null;
  owner = null;
  session++;
  pending.clear();
  inFlight.clear();
  sending = false;
  if (timer !== null) {
    clearTimeout(timer);
    timer = null;
  }
  if (retryTimer !== null) {
    clearTimeout(retryTimer);
    retryTimer = null;
  }
  unsentInMemory.clear();
  gaveUpListener = null;
}
