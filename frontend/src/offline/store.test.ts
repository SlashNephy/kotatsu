import { renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { broadcastExtendedFontUrl, broadcastFontUrl } from '../yunomi/broadcastFont';
import { finishBackgroundSave } from './backgroundFinish';
import type { OfflineMeta } from './offline';
import type { SaveSource } from './store';

type Store = typeof import('./store');

function notFound(): DOMException {
  return new DOMException('not found', 'NotFoundError');
}

// FakeFile と FakeDirectory は、テストのためのメモリの上の OPFS。ハンドルは名前でなく実体を指し、
// 消したディレクトリのハンドルからは読み書きできない。
class FakeFile {
  readonly kind = 'file';
  content = '';

  constructor(private readonly parent: FakeDirectory) {}

  async getFile() {
    if (this.parent.removed) {
      throw notFound();
    }
    const text = this.content;

    return { text: async () => text, size: text.length };
  }

  // createWritable は、OPFS と同じく、閉じるまで書いた内容を反映しない。keepExistingData なら、今の内容から書き始め、seek で位置を移せる。
  async createWritable(options?: { keepExistingData?: boolean }) {
    if (this.parent.removed) {
      throw notFound();
    }
    let buffer = options?.keepExistingData ? this.content : '';
    let position = 0;
    const decoder = new TextDecoder();
    const put = (text: string) => {
      buffer = buffer.slice(0, position) + text + buffer.slice(position + text.length);
      position += text.length;
    };
    const commit = () => {
      if (this.parent.removed) {
        throw notFound();
      }
      this.content = buffer;
    };
    const stream = new WritableStream<Uint8Array>({
      write: (chunk) => put(decoder.decode(chunk)),
      close: commit,
    });

    return Object.assign(stream, {
      write: async (data: string | Uint8Array) =>
        put(typeof data === 'string' ? data : decoder.decode(data)),
      seek: async (offset: number) => {
        position = offset;
      },
      close: async () => commit(),
      abort: async () => {},
    });
  }
}

class FakeDirectory {
  readonly kind = 'directory';
  readonly children = new Map<string, FakeDirectory | FakeFile>();
  removed = false;
  // onOpen は、このディレクトリのファイルを開くときに 1 度だけ呼ぶ。ほかのタブの動きを差し込むのに使う。
  // Promise を返すと、それが終わるまで開くのを待たせる。
  onOpen: ((name: string) => Promise<void> | void) | null = null;

  async getDirectoryHandle(name: string, options?: { create?: boolean }) {
    if (this.removed) {
      throw notFound();
    }
    const child = this.children.get(name);
    if (child instanceof FakeDirectory) {
      return child;
    }
    if (child !== undefined || !options?.create) {
      throw notFound();
    }
    const created = new FakeDirectory();
    this.children.set(name, created);

    return created;
  }

  async getFileHandle(name: string, options?: { create?: boolean }) {
    const hook = this.onOpen;
    this.onOpen = null;
    await hook?.(name);
    if (this.removed) {
      throw notFound();
    }
    const child = this.children.get(name);
    if (child instanceof FakeFile) {
      return child;
    }
    if (child !== undefined || !options?.create) {
      throw notFound();
    }
    const created = new FakeFile(this);
    this.children.set(name, created);

    return created;
  }

  async removeEntry(name: string) {
    const child = this.children.get(name);
    if (child === undefined) {
      throw notFound();
    }
    if (child instanceof FakeDirectory) {
      child.markRemoved();
    }
    this.children.delete(name);
  }

  async *entries(): AsyncGenerator<[string, FakeDirectory | FakeFile]> {
    yield* this.children;
  }

  markRemoved() {
    this.removed = true;
    for (const child of this.children.values()) {
      if (child instanceof FakeDirectory) {
        child.markRemoved();
      }
    }
  }

  // put は、テストの初めに置いておくファイルを書く。
  put(name: string, content: string) {
    const file = new FakeFile(this);
    file.content = content;
    this.children.set(name, file);
  }
}

// FakeLocks は、Web Locks のうち、保存が使う ifAvailable の要求だけを扱う。held に名前を入れると、ほかのタブが持っているとみなす。
class FakeLocks {
  readonly held = new Set<string>();

  async request<T>(
    name: string,
    optionsOrCallback:
      | { ifAvailable?: boolean }
      | ((lock: { name: string } | null) => Promise<T> | T),
    maybeCallback?: (lock: { name: string } | null) => Promise<T> | T,
  ): Promise<T> {
    const options = typeof optionsOrCallback === 'function' ? {} : optionsOrCallback;
    const callback = typeof optionsOrCallback === 'function' ? optionsOrCallback : maybeCallback!;
    if (this.held.has(name)) {
      if (options.ifAvailable) {
        return callback(null);
      }
      // ifAvailable でなければ、放されるまで待つ。
      await vi.waitFor(
        () => {
          if (this.held.has(name)) {
            throw new Error('still held');
          }
        },
        { timeout: 1000, interval: 5 },
      );
    }
    this.held.add(name);
    try {
      return await callback({ name });
    } finally {
      this.held.delete(name);
    }
  }
}

const streamUrl = '/internal/streams/recordings/rec-1';

const source: SaveSource = {
  id: 'rec-1',
  name: '番組',
  serviceName: '局',
  startAt: '2026-10-31T12:00:00Z',
  endAt: '2026-10-31T12:30:00Z',
  recordedFrom: '2026-10-31T11:59:30Z',
  recordedUntil: '2026-10-31T12:30:10Z',
  gaps: [],
  streamUrl,
  jikkyoCommentsUrl: null,
  files: [],
};

function metaOf(id: string): string {
  const meta: OfflineMeta = {
    version: 1,
    id,
    name: '番組',
    serviceName: '局',
    startAt: '2026-10-31T12:00:00Z',
    endAt: '2026-10-31T12:30:00Z',
    recordedFrom: '2026-10-31T11:59:30Z',
    recordedUntil: '2026-10-31T12:30:10Z',
    gaps: [],
    size: 3,
    jikkyo: false,
    timeZone: 'Asia/Tokyo',
    savedAt: '2026-11-01T00:00:00Z',
  };

  return JSON.stringify(meta);
}

const fontUrls: readonly string[] = [broadcastFontUrl, broadcastExtendedFontUrl];

let opfs: FakeDirectory;
let recordings: FakeDirectory;
let locks: FakeLocks;
// fetchFont は、字幕のフォントを読むときの応答。テストごとに差し替える。
let fetchFont: (init: RequestInit | undefined) => Promise<Response>;
let store: Store;

// stubNavigator は、メモリの上の OPFS と、渡した Web Locks を持つ navigator にする。locks が undefined なら、Web Locks のないブラウザになる。
function stubNavigator(locks: FakeLocks | undefined) {
  vi.stubGlobal('navigator', {
    storage: {
      getDirectory: () => Promise.resolve(opfs),
      estimate: () => Promise.resolve({ quota: 1_000_000, usage: 0 }),
      persist: () => Promise.resolve(true),
      persisted: () => Promise.resolve(true),
    },
    locks,
  });
}

beforeEach(async () => {
  opfs = new FakeDirectory();
  recordings = await opfs.getDirectoryHandle('offline-recordings', { create: true });
  locks = new FakeLocks();
  fetchFont = () => Promise.resolve(new Response('font'));
  stubNavigator(locks);
  vi.stubGlobal('fetch', (input: string, init?: RequestInit) => {
    if (input === streamUrl) {
      return Promise.resolve(
        new Response(new Uint8Array([1, 2, 3]), { headers: { 'Content-Length': '3' } }),
      );
    }
    if (fontUrls.includes(input)) {
      return fetchFont(init);
    }

    return Promise.reject(new Error(`unexpected fetch: ${input}`));
  });
  // 保存の状態はモジュールに持つので、テストごとに読み込み直す。
  vi.resetModules();
  store = await import('./store');
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('saveRecording', () => {
  test('保存し終えたら、一覧に出す', async () => {
    expect(await store.saveRecording(source)).toEqual({ kind: 'saved', size: 3 });

    expect(store.savedOfflineRecordings().map((meta) => meta.id)).toEqual(['rec-1']);
    expect(recordings.children.has('rec-1')).toBe(true);
  });

  test('字幕のフォントを読む間に中止したら、保存せずに書きかけのファイルを消す (#2329)', async () => {
    fetchFont = () => {
      store.cancelSave(source.id);

      return Promise.resolve(new Response('font'));
    };
    const { result } = renderHook(() => store.useOfflineRecordings());

    expect(await store.saveRecording(source)).toEqual({ kind: 'canceled' });

    expect(store.savedOfflineRecordings()).toEqual([]);
    expect(recordings.children.has('rec-1')).toBe(false);
    expect(result.current.states.has('rec-1')).toBe(false);
  });

  test('映像を読めなければ、失敗を返し、書きかけのファイルを消す', async () => {
    const { result } = renderHook(() => store.useOfflineRecordings());

    expect(await store.saveRecording({ ...source, streamUrl: '/missing' })).toEqual({
      kind: 'error',
      reason: 'failed',
    });
    expect(recordings.children.has('rec-1')).toBe(false);
    expect(result.current.states.has('rec-1')).toBe(false);
  });

  test('ほかのタブが同じ録画を保存していれば、保存せずに理由を返す', async () => {
    const { result } = renderHook(() => store.useOfflineRecordings());

    await locks.request('kotatsu-offline-recording:rec-1', {}, async () => {
      expect(await store.saveRecording(source)).toEqual({ kind: 'error', reason: 'busy' });
    });
    expect(result.current.states.has('rec-1')).toBe(false);
    // ほかのタブが終えた後は、保存できる。
    expect(await store.saveRecording(source)).toEqual({ kind: 'saved', size: 3 });
  });

  test('このタブで保存している途中なら、重ねて始めない', async () => {
    const first = store.saveRecording(source);

    expect(await store.saveRecording(source)).toEqual({ kind: 'running' });
    expect(await first).toEqual({ kind: 'saved', size: 3 });
  });

  test('端末の空きが足りなければ、書かずに理由を返す', async () => {
    // 1 MB の空きに、2 MB の録画を保存する。
    vi.stubGlobal('fetch', () =>
      Promise.resolve(
        new Response(new Uint8Array([1]), { headers: { 'Content-Length': '2000000' } }),
      ),
    );

    expect(await store.saveRecording(source)).toEqual({ kind: 'error', reason: 'quota' });
    expect(store.savedOfflineRecordings()).toEqual([]);
  });

  test('字幕のフォントの読み込みが返らなくても、中止すれば保存を抜ける (#2329)', async () => {
    let fontRequested = false;
    // 中止のシグナルを受け取ったときだけ返る。シグナルを渡されなければ、ずっと返らない。
    fetchFont = (init) => {
      fontRequested = true;

      return new Promise((_, reject) => {
        init?.signal?.addEventListener('abort', () => reject(init.signal?.reason));
      });
    };
    let settled = false;
    const saving = store.saveRecording(source).then(() => {
      settled = true;
    });
    await vi.waitFor(() => expect(fontRequested).toBe(true));

    store.cancelSave(source.id);

    await vi.waitFor(() => expect(settled).toBe(true), { timeout: 1000 });
    await saving;
    expect(store.savedOfflineRecordings()).toEqual([]);
    expect(recordings.children.has('rec-1')).toBe(false);
  });
});

describe('refreshOfflineRecordings', () => {
  // 書きかけの残り (a) を見た後、次の録画 (b) を読む間に、ほかのタブの動きを差し込む。
  async function prepare(): Promise<{ leftover: FakeDirectory; next: FakeDirectory }> {
    const leftover = await recordings.getDirectoryHandle('a', { create: true });
    leftover.put('video.m2ts', 'partial');
    const next = await recordings.getDirectoryHandle('b', { create: true });
    next.put('video.m2ts', 'video');
    next.put('meta.json', metaOf('b'));

    return { leftover, next };
  }

  test('書きかけの残りは消す', async () => {
    await prepare();

    await store.refreshOfflineRecordings();

    expect([...recordings.children.keys()]).toEqual(['b']);
    expect(store.savedOfflineRecordings().map((meta) => meta.id)).toEqual(['b']);
  });

  test('一覧を回る間に、ほかのタブが保存し始めた録画は消さない (#2330)', async () => {
    const { next } = await prepare();
    next.onOpen = () => {
      locks.held.add('kotatsu-offline-recording:a');
    };

    await store.refreshOfflineRecordings();

    expect(recordings.children.has('a')).toBe(true);
  });

  test('Web Locks がなくても、消す前にこのタブで保存し始めた録画は消さない (#2330)', async () => {
    stubNavigator(undefined);
    const { leftover } = await prepare();
    // 保存は字幕のフォントを読むところで止めておく。
    let fontRequested = false;
    const pendingFonts: (() => void)[] = [];
    fetchFont = () => {
      fontRequested = true;

      return new Promise((resolve) => {
        pendingFonts.push(() => resolve(new Response('font')));
      });
    };
    const saves: Promise<unknown>[] = [];
    // 1 度目は一覧を回るときに、2 度目は消す前に確認するときに開く。2 度目に、このタブで保存し始め、
    // 保存が映像を書き終えるまで確認を待たせる。
    leftover.onOpen = () => {
      leftover.onOpen = async () => {
        saves.push(store.saveRecording({ ...source, id: 'a' }));
        await vi.waitFor(() => expect(fontRequested).toBe(true));
      };
    };

    await store.refreshOfflineRecordings();
    for (const release of pendingFonts) {
      release();
    }
    await Promise.all(saves);

    expect(saves).toHaveLength(1);
    expect(store.savedOfflineRecordings().map((meta) => meta.id)).toContain('a');
  });

  test('一覧を回る間に、ほかのタブが保存し終えた録画は消さない (#2330)', async () => {
    const { leftover, next } = await prepare();
    next.onOpen = () => leftover.put('meta.json', metaOf('a'));

    await store.refreshOfflineRecordings();

    expect(recordings.children.has('a')).toBe(true);
  });
});

// pendingOf は、保存の途中の記録 (pending.json) を作る。
function pendingOf(total: number | null, startedAt = new Date().toISOString()): string {
  return JSON.stringify({
    version: 1,
    mode: 'direct',
    meta: {
      version: 1,
      id: 'rec-1',
      name: '番組',
      serviceName: '局',
      startAt: '2026-10-31T12:00:00Z',
      endAt: '2026-10-31T12:30:00Z',
      recordedFrom: '2026-10-31T11:59:30Z',
      recordedUntil: '2026-10-31T12:30:10Z',
      gaps: [],
      timeZone: 'Asia/Tokyo',
    },
    streamUrl,
    jikkyoCommentsUrl: null,
    total,
    files: [],
    startedAt,
  });
}

// stubStream は、録画の配信を、全体が whole の内容のファイルとして返す。Range を付けたら、その位置からを 206 で返す。
function stubStream(whole: string, requests: (string | null)[] = []) {
  vi.stubGlobal('fetch', (input: string, init?: RequestInit) => {
    if (input === streamUrl) {
      const range = new Headers(init?.headers).get('Range');
      requests.push(range);
      const from = Number(/^bytes=(\d+)-$/.exec(range ?? '')?.[1] ?? 0);
      const body = new TextEncoder().encode(whole.slice(from));

      return Promise.resolve(
        from > 0
          ? new Response(body, {
              status: 206,
              headers: { 'Content-Range': `bytes ${from}-${whole.length - 1}/${whole.length}` },
            })
          : new Response(body, { headers: { 'Content-Length': String(whole.length) } }),
      );
    }
    if (fontUrls.includes(input)) {
      return fetchFont(init);
    }

    return Promise.reject(new Error(`unexpected fetch: ${input}`));
  });
}

describe('続きからの保存 (#2837)', () => {
  test('止まったところから Range で続きを読み、保存し終える', async () => {
    const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
    directory.put('pending.json', pendingOf(10));
    directory.put('video.m2ts', 'abcde');
    const requests: (string | null)[] = [];
    stubStream('abcdefghij', requests);

    const unfinished = await store.resumeUnfinishedSaves();
    expect(unfinished.map((save) => save.id)).toEqual(['rec-1']);
    expect(await unfinished[0]!.saving).toEqual({ kind: 'saved', size: 10 });

    expect(requests).toEqual(['bytes=5-']);
    await expect(
      (await (await directory.getFileHandle('video.m2ts')).getFile()).text(),
    ).resolves.toBe('abcdefghij');
    expect(directory.children.has('pending.json')).toBe(false);
    expect(store.savedOfflineRecordings().map((meta) => meta.size)).toEqual([10]);
  });

  test('録画の長さが変わっていたら、最初から読み直す', async () => {
    const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
    directory.put('pending.json', pendingOf(10));
    directory.put('video.m2ts', 'abcde');
    const requests: (string | null)[] = [];
    stubStream('ABCDEFGHIJKL', requests);

    const [save] = await store.resumeUnfinishedSaves();
    expect(await save!.saving).toEqual({ kind: 'saved', size: 12 });

    expect(requests).toEqual(['bytes=5-', null]);
    await expect(
      (await (await directory.getFileHandle('video.m2ts')).getFile()).text(),
    ).resolves.toBe('ABCDEFGHIJKL');
  });

  // 途中の記録には新しい長さを書くので、前の映像が残っていると、次に開いたときに新しい録画の続きとして足してしまう。
  test('録画の長さが変わって読み直す途中でタブを閉じても、前の映像を残さない', async () => {
    const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
    directory.put('pending.json', pendingOf(10));
    directory.put('video.m2ts', 'abcde');
    const textOf = async (name: string) =>
      (await (await directory.getFileHandle(name)).getFile()).text();
    const left: string[] = [];
    vi.stubGlobal('fetch', (input: string, init?: RequestInit) => {
      if (input !== streamUrl) {
        return fetchFont(init);
      }
      if (new Headers(init?.headers).has('Range')) {
        return Promise.resolve(
          new Response('FGHIJKL', { status: 206, headers: { 'Content-Range': 'bytes 5-11/12' } }),
        );
      }
      const body = new ReadableStream<Uint8Array>(
        {
          async pull(controller) {
            // ここでタブを閉じたときに、端末に残っているもの。
            left.push(
              await textOf('video.m2ts'),
              String(JSON.parse(await textOf('pending.json')).total),
            );
            controller.enqueue(new TextEncoder().encode('ABCDEFGHIJKL'));
            controller.close();
          },
        },
        { highWaterMark: 0 },
      );

      return Promise.resolve(new Response(body, { headers: { 'Content-Length': '12' } }));
    });

    const [save] = await store.resumeUnfinishedSaves();
    expect(await save!.saving).toEqual({ kind: 'saved', size: 12 });

    expect(left).toEqual(['', '12']);
    await expect(textOf('video.m2ts')).resolves.toBe('ABCDEFGHIJKL');
  });

  test('受け取る途中で回線が切れたら、書いた分と途中の記録を残し、一覧を読み直しても消さない', async () => {
    vi.stubGlobal('fetch', (input: string) => {
      if (input === streamUrl) {
        // 1 回目の読み取りで 3 バイトを渡し、2 回目で回線が切れる。
        let pulls = 0;
        const body = new ReadableStream<Uint8Array>({
          pull(controller) {
            pulls += 1;
            if (pulls === 1) {
              controller.enqueue(new TextEncoder().encode('abc'));
            } else {
              controller.error(new TypeError('network error'));
            }
          },
        });

        return Promise.resolve(new Response(body, { headers: { 'Content-Length': '10' } }));
      }

      return Promise.reject(new Error(`unexpected fetch: ${input}`));
    });

    expect(await store.saveRecording(source)).toEqual({ kind: 'error', reason: 'interrupted' });

    const directory = await recordings.getDirectoryHandle('rec-1');
    await expect(
      (await (await directory.getFileHandle('video.m2ts')).getFile()).text(),
    ).resolves.toBe('abc');
    expect(directory.children.has('pending.json')).toBe(true);
    await store.refreshOfflineRecordings();
    expect(recordings.children.has('rec-1')).toBe(true);
  });

  test('7 日より前に始めたまま放っておいた保存の途中のものは、一覧を読み直すときに消す', async () => {
    const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
    directory.put(
      'pending.json',
      pendingOf(10, new Date(Date.now() - 8 * 24 * 3_600_000).toISOString()),
    );
    directory.put('video.m2ts', 'abcde');

    await store.refreshOfflineRecordings();

    expect(recordings.children.has('rec-1')).toBe(false);
  });

  test('続きを受け取り始めたら、7 日を数え直す', async () => {
    const day = 24 * 3_600_000;
    const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
    // 6 日前に始め、まだ書き終えていない保存。
    directory.put('pending.json', pendingOf(10, new Date(Date.now() - 6 * day).toISOString()));
    directory.put('video.m2ts', 'abcde');
    // 続きを少し受け取ったところで、また回線が切れる。
    vi.stubGlobal('fetch', () => {
      let pulls = 0;
      const body = new ReadableStream<Uint8Array>({
        pull(controller) {
          pulls += 1;
          if (pulls === 1) {
            controller.enqueue(new TextEncoder().encode('fgh'));
          } else {
            controller.error(new TypeError('network error'));
          }
        },
      });

      return Promise.resolve(
        new Response(body, { status: 206, headers: { 'Content-Range': 'bytes 5-9/10' } }),
      );
    });
    const [save] = await store.resumeUnfinishedSaves();
    expect(await save!.saving).toEqual({ kind: 'error', reason: 'interrupted' });

    vi.useFakeTimers({ toFake: ['Date'] });
    try {
      // 最初に始めてから 8 日、続きを受け取り始めてから 2 日。
      vi.setSystemTime(Date.now() + 2 * day);
      await store.refreshOfflineRecordings();
      expect(recordings.children.has('rec-1')).toBe(true);

      // 続きを受け取り始めてから 8 日。
      vi.setSystemTime(Date.now() + 6 * day);
      await store.refreshOfflineRecordings();
      expect(recordings.children.has('rec-1')).toBe(false);
    } finally {
      vi.useRealTimers();
    }
  });
});

describe('続きからの保存の失敗と競合 (#2837)', () => {
  test('続きを読めなければ (オフラインに戻ったなど)、書いた分と途中の記録を残す', async () => {
    const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
    directory.put('pending.json', pendingOf(10));
    directory.put('video.m2ts', 'abcde');
    vi.stubGlobal('fetch', () => Promise.reject(new TypeError('network error')));

    const [save] = await store.resumeUnfinishedSaves();
    expect(await save!.saving).toEqual({ kind: 'error', reason: 'interrupted' });

    expect(recordings.children.has('rec-1')).toBe(true);
    expect(directory.children.has('pending.json')).toBe(true);
    await expect(
      (await (await directory.getFileHandle('video.m2ts')).getFile()).text(),
    ).resolves.toBe('abcde');
  });

  test.each([
    { status: 404, result: { kind: 'error', reason: 'failed' }, remains: false },
    // ログインが切れたときや、サーバーが止まっているときは、後で続きを読める。
    { status: 401, result: { kind: 'error', reason: 'interrupted' }, remains: true },
    { status: 503, result: { kind: 'error', reason: 'interrupted' }, remains: true },
  ])('続きを読むと $status が返れば、書いた分を残すか: $remains', async (tt) => {
    const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
    directory.put('pending.json', pendingOf(10));
    directory.put('video.m2ts', 'abcde');
    vi.stubGlobal('fetch', () => Promise.resolve(new Response('', { status: tt.status })));

    const [save] = await store.resumeUnfinishedSaves();
    expect(await save!.saving).toEqual(tt.result);

    expect(recordings.children.has('rec-1')).toBe(tt.remains);
  });

  test('続きを読むと一時的なエラーが返れば、すぐに読み直せても、書いた分を残す', async () => {
    const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
    directory.put('pending.json', pendingOf(10));
    directory.put('video.m2ts', 'abcde');
    vi.stubGlobal('fetch', (_: string, init?: RequestInit) =>
      Promise.resolve(
        new Headers(init?.headers).has('Range')
          ? new Response('', { status: 503 })
          : new Response('abcdefghij', { headers: { 'Content-Length': '10' } }),
      ),
    );

    const [save] = await store.resumeUnfinishedSaves();
    expect(await save!.saving).toEqual({ kind: 'error', reason: 'interrupted' });

    await expect(
      (await (await directory.getFileHandle('video.m2ts')).getFile()).text(),
    ).resolves.toBe('abcde');
  });

  // 空き (13 - 5 = 8 バイト) は新しい長さ (12 バイト) より小さいが、前の映像 (5 バイト) を消せば入る。
  test('録画の長さが変わって読み直すときは、前の映像を消して空く分も、端末の空きに数える', async () => {
    const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
    directory.put('pending.json', pendingOf(10));
    directory.put('video.m2ts', 'abcde');
    vi.spyOn(navigator.storage, 'estimate').mockResolvedValue({ quota: 13, usage: 5 });
    vi.stubGlobal('fetch', (input: string, init?: RequestInit) => {
      if (input !== streamUrl) {
        return fetchFont(init);
      }

      return Promise.resolve(
        new Headers(init?.headers).has('Range')
          ? new Response('FGHIJKL', { status: 206, headers: { 'Content-Range': 'bytes 5-11/12' } })
          : new Response('ABCDEFGHIJKL', { headers: { 'Content-Length': '12' } }),
      );
    });

    const [save] = await store.resumeUnfinishedSaves();
    expect(await save!.saving).toEqual({ kind: 'saved', size: 12 });
  });

  test('ほかのタブが続きを保存している途中なら、終わるのを待ち、保存し終えていれば何もしない', async () => {
    const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
    directory.put('pending.json', pendingOf(10));
    directory.put('video.m2ts', 'abcde');
    locks.held.add('kotatsu-offline-recording:rec-1');
    const onStart = vi.fn();
    const requests: (string | null)[] = [];
    stubStream('abcdefghij', requests);

    const [save] = await store.resumeUnfinishedSaves(onStart);
    // ほかのタブが保存し終え、ロックを放す。
    directory.put('meta.json', metaOf('rec-1'));
    await directory.removeEntry('pending.json');
    locks.held.delete('kotatsu-offline-recording:rec-1');

    expect(await save!.saving).toEqual({ kind: 'running' });
    expect(onStart).not.toHaveBeenCalled();
    expect(requests).toEqual([]);
  });

  test('読み直す前のページがロックを放していなくても、放した後に続きから保存する', async () => {
    const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
    directory.put('pending.json', pendingOf(10));
    directory.put('video.m2ts', 'abcde');
    locks.held.add('kotatsu-offline-recording:rec-1');
    const onStart = vi.fn();
    const requests: (string | null)[] = [];
    stubStream('abcdefghij', requests);

    const [save] = await store.resumeUnfinishedSaves(onStart);
    locks.held.delete('kotatsu-offline-recording:rec-1');

    expect(await save!.saving).toEqual({ kind: 'saved', size: 10 });
    expect(onStart).toHaveBeenCalledWith({ id: 'rec-1', name: '番組' });
    expect(requests).toEqual(['bytes=5-']);
  });

  test('映像を書き終えてから止まったものは、映像を読み直さずに保存し終える', async () => {
    const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
    directory.put('pending.json', pendingOf(10));
    directory.put('video.m2ts', 'abcdefghij');
    const requests: (string | null)[] = [];
    stubStream('abcdefghij', requests);

    const [save] = await store.resumeUnfinishedSaves();
    expect(await save!.saving).toEqual({ kind: 'saved', size: 10 });
    expect(requests).toEqual([]);
  });
});

describe('finishBackgroundSave (#2837)', () => {
  const base = 'https://kotatsu.test/sw.js';
  const record = (url: string, response: Response | Promise<Response>) => ({
    url: new URL(url, base).href,
    response: Promise.resolve(response),
  });

  test('実況の過去ログを受け取れなくても、映像を受け取れていれば保存する', async () => {
    const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
    directory.put(
      'pending.json',
      JSON.stringify({
        ...JSON.parse(pendingOf(null)),
        mode: 'background',
        jikkyoCommentsUrl: '/jikkyo',
      }),
    );

    const message = await finishBackgroundSave(
      recordings as unknown as FileSystemDirectoryHandle,
      'rec-1',
      [
        record(streamUrl, new Response('abc')),
        record('/jikkyo', new Response('', { status: 404 })),
      ],
      base,
      new Date('2026-11-01T00:00:00Z'),
    );

    expect(message).toEqual({ kind: 'saved', id: 'rec-1', size: 3 });
    expect(directory.children.has('pending.json')).toBe(false);
    expect(directory.children.has('jikkyo.json')).toBe(false);
    const meta = JSON.parse(
      await (await (await directory.getFileHandle('meta.json')).getFile()).text(),
    );
    expect(meta).toMatchObject({
      id: 'rec-1',
      size: 3,
      jikkyo: false,
      savedAt: '2026-11-01T00:00:00.000Z',
    });
  });

  test.each([
    ['映像を受け取れなかった', [record(streamUrl, new Response('', { status: 500 }))], true],
    ['保存の途中の記録がない', [record(streamUrl, new Response('abc'))], false],
  ])('%s なら、ディレクトリを消して失敗を返す', async (_, records, withPending) => {
    const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
    if (withPending) {
      directory.put(
        'pending.json',
        JSON.stringify({ ...JSON.parse(pendingOf(null)), mode: 'background' }),
      );
    }

    const message = await finishBackgroundSave(
      recordings as unknown as FileSystemDirectoryHandle,
      'rec-1',
      records,
      base,
      new Date(),
    );

    expect(message).toEqual({ kind: 'failed', id: 'rec-1' });
    expect(recordings.children.has('rec-1')).toBe(false);
  });
});

describe('countOfflineRecordings', () => {
  const put = async (id: string, name: string, content: string) =>
    (await recordings.getDirectoryHandle(id, { create: true })).put(name, content);

  test('端末に何もなければ、どちらも 0 件にする', async () => {
    expect(await store.countOfflineRecordings()).toEqual({ saved: 0, saving: 0 });
  });

  test('保存し終えたものと、保存している途中のものを分けて数え、書きかけの残りは数えない', async () => {
    await put('saved', 'meta.json', metaOf('saved'));
    // 止まったが、続きから保存できるもの。
    await put('rec-1', 'pending.json', pendingOf(10));
    // ほかのタブが保存している途中のもの。
    await put('other-tab', 'video.m2ts', 'ab');
    locks.held.add('kotatsu-offline-recording:other-tab');
    await put('leftover', 'video.m2ts', 'ab');

    expect(await store.countOfflineRecordings()).toEqual({ saved: 1, saving: 2 });
  });

  test('このタブで保存し始めたばかりで、まだ端末に何も書いていないものも数える', async () => {
    const saving = store.saveRecording(source);

    expect(await store.countOfflineRecordings()).toEqual({ saved: 0, saving: 1 });
    await saving;
    expect(await store.countOfflineRecordings()).toEqual({ saved: 1, saving: 0 });
  });

  test('端末の保存先を読めなければ、このタブで保存しているものだけを数える', async () => {
    Object.assign(navigator.storage, { getDirectory: () => Promise.reject(notFound()) });

    expect(await store.countOfflineRecordings()).toEqual({ saved: 0, saving: 0 });
  });
});

describe('removeAllOfflineRecordings (#2837)', () => {
  test('保存し終えたものも、続きから保存する途中のものも消す', async () => {
    (await recordings.getDirectoryHandle('rec-2', { create: true })).put(
      'meta.json',
      metaOf('rec-2'),
    );
    const pending = await recordings.getDirectoryHandle('rec-1', { create: true });
    pending.put('pending.json', pendingOf(10));
    pending.put('video.m2ts', 'abcde');
    await store.refreshOfflineRecordings();

    await store.removeAllOfflineRecordings();

    expect([...recordings.children.keys()]).toEqual([]);
    expect(store.savedOfflineRecordings()).toEqual([]);
  });

  test('このタブで保存している途中のものは止める', async () => {
    const saving = store.saveRecording(source);

    await store.removeAllOfflineRecordings();

    expect(await saving).toEqual({ kind: 'canceled' });
    expect(recordings.children.has('rec-1')).toBe(false);
  });
});

test('保存の永続化の答えが返らなくても (Firefox が尋ねている間)、保存し終える (#2837)', async () => {
  Object.assign(navigator.storage, { persist: () => new Promise<boolean>(() => {}) });

  expect(await store.saveRecording(source)).toEqual({ kind: 'saved', size: 3 });
});
