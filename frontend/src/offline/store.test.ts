import { renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { broadcastExtendedFontUrl, broadcastFontUrl } from '../yunomi/broadcastFont';
import { finishBackgroundSave, settleBackgroundFetch } from './backgroundFinish';
import type { OfflineMeta } from './offline';
import { backgroundFetchId, lockName, saveChannelName, type SaveMessage } from './pending';
import type { SaveSource } from './store';

type Store = typeof import('./store');

function notFound(): DOMException {
  return new DOMException('not found', 'NotFoundError');
}

// FakeFile と FakeDirectory は、テストのためのメモリの上の OPFS。ハンドルは名前でなく実体を指し、
// 消したディレクトリのハンドルからは読み書きできない。Chromium と同じく、書いている途中のファイルと、それを含むディレクトリは消せない。
class FakeFile {
  readonly kind = 'file';
  content = '';
  // writers は、閉じていない createWritable の数。
  writers = 0;

  constructor(private readonly parent: FakeDirectory) {}

  async getFile() {
    if (this.parent.removed) {
      throw notFound();
    }
    const text = this.content;

    return { text: async () => text, size: text.length };
  }

  writing(): boolean {
    return this.writers > 0;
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
    this.writers += 1;
    let open = true;
    const release = () => {
      if (open) {
        open = false;
        this.writers -= 1;
      }
    };
    const commit = () => {
      release();
      if (this.parent.removed) {
        throw notFound();
      }
      this.content = buffer;
    };
    const stream = new WritableStream<Uint8Array>({
      write: (chunk) => put(decoder.decode(chunk)),
      close: commit,
      abort: release,
    });

    return Object.assign(stream, {
      write: async (data: string | Uint8Array) =>
        put(typeof data === 'string' ? data : decoder.decode(data)),
      seek: async (offset: number) => {
        position = offset;
      },
      close: async () => commit(),
      abort: async () => release(),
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
    if (child.writing()) {
      throw new DOMException('the entry is being written', 'NoModificationAllowedError');
    }
    if (child instanceof FakeDirectory) {
      child.markRemoved();
    }
    this.children.delete(name);
  }

  writing(): boolean {
    return [...this.children.values()].some((child) => child.writing());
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

// FakeLocks は、Web Locks のうち、保存が使うものだけを扱う。held に名前を入れると、ほかのタブが持っているとみなす。
class FakeLocks {
  readonly held = new Set<string>();

  async request<T>(
    name: string,
    optionsOrCallback:
      | { ifAvailable?: boolean; signal?: AbortSignal }
      | ((lock: { name: string } | null) => Promise<T> | T),
    maybeCallback?: (lock: { name: string } | null) => Promise<T> | T,
  ): Promise<T> {
    const options = typeof optionsOrCallback === 'function' ? {} : optionsOrCallback;
    const callback = typeof optionsOrCallback === 'function' ? optionsOrCallback : maybeCallback!;
    if (this.held.has(name)) {
      if (options.ifAvailable) {
        return callback(null);
      }
      // ifAvailable でなければ、放されるか、signal で打ち切られるまで待つ。
      while (this.held.has(name)) {
        options.signal?.throwIfAborted();
        await new Promise((resolve) => setTimeout(resolve, 5));
      }
    }
    this.held.add(name);
    try {
      return await callback({ name });
    } finally {
      this.held.delete(name);
    }
  }

  async query() {
    return { held: [...this.held].map((name) => ({ name })), pending: [] };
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

  test('ほかのタブが同じ録画を保存し終えていれば、消して読み直さずに保存できたと返す', async () => {
    const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
    directory.put('video.m2ts', 'abc');
    directory.put('meta.json', metaOf('rec-1'));
    vi.stubGlobal('fetch', () => Promise.resolve(new Response(null, { status: 503 })));

    expect(await store.saveRecording(source)).toEqual({ kind: 'saved', size: 3 });

    expect(store.savedOfflineRecordings().map((meta) => meta.id)).toEqual(['rec-1']);
    expect(store.isSaving('rec-1')).toBe(false);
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

test('ファイルの欠けた録画も、一覧から消せる', async () => {
  const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
  directory.put('meta.json', metaOf('rec-1'));

  await store.removeOfflineRecording('rec-1');

  expect(recordings.children.has('rec-1')).toBe(false);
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
    {
      name: '映像を受け取れなかった',
      response: new Response('', { status: 500 }),
      pending: JSON.stringify({ ...JSON.parse(pendingOf(null)), mode: 'background' }),
      kind: 'failed',
    },
    {
      name: '保存の途中の記録が壊れている',
      response: new Response('abc'),
      pending: '{',
      kind: 'failed',
    },
    // 書き始める前に、保存を取りやめた。
    {
      name: '保存の途中の記録がない',
      response: new Response('abc'),
      pending: null,
      kind: 'canceled',
    },
  ])('$name なら、ディレクトリを消して $kind を返す', async (tt) => {
    const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
    if (tt.pending !== null) {
      directory.put('pending.json', tt.pending);
    }

    const message = await finishBackgroundSave(
      recordings as unknown as FileSystemDirectoryHandle,
      'rec-1',
      [record(streamUrl, tt.response)],
      base,
      new Date(),
    );

    expect(message).toEqual({ kind: tt.kind, id: 'rec-1' });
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

// FakeFetch は、ブラウザが受け取っている録画 rec-1 (Background Fetch の登録)。url は頼んだ映像の URL、body は受け取った映像。
class FakeFetch extends EventTarget {
  // settled は、最後に受け取り終えた登録。
  static settled: FakeFetch | null = null;
  downloaded = 0;
  result = '';
  body: BodyInit = 'abc';
  status = 200;

  constructor(
    private readonly registrations: Map<string, FakeFetch>,
    readonly url = streamUrl,
    readonly id = backgroundFetchId('rec-1'),
  ) {
    super();
    // ブラウザは、同じ ID で重ねて登録させない。
    if (registrations.has(this.id)) {
      throw new TypeError('There already is a registration for the given id.');
    }
    registrations.set(this.id, this);
  }

  // settle は、受け取りを終える。Chromium は、Service Worker が書き始める前に、登録を返さなくなる。
  settle() {
    this.registrations.delete(this.id);
    FakeFetch.settled = this;
    this.result = 'success';
    this.dispatchEvent(new Event('progress'));
  }

  // abort は、受け取りを止める。受け取り終えた後は、同じ ID の新しい受け取りがあっても、何もせずに false を返す。
  async abort() {
    if (this.registrations.get(this.id) !== this) {
      return false;
    }
    this.registrations.delete(this.id);
    this.result = 'failure';
    this.dispatchEvent(new Event('progress'));

    return true;
  }

  async matchAll() {
    return [
      {
        request: { url: new URL(this.url, location.href).href },
        responseReady: Promise.resolve(new Response(this.body, { status: this.status })),
      },
    ];
  }
}

// FakeChannel は、同じ名前のほかの BroadcastChannel に、delay ミリ秒後に届ける。実際のブラウザと同じく、postMessage が返る前には
// 届かず、届くまでに閉じたものには届かない。
class FakeChannel {
  static readonly open = new Set<FakeChannel>();
  static delay = 0;
  // muted は、届けない BroadcastChannel の名前。
  static muted: string | null = null;
  onmessage: ((event: { data: unknown }) => void) | null = null;

  constructor(readonly name: string) {
    FakeChannel.open.add(this);
  }

  postMessage(data: unknown) {
    if (this.name === FakeChannel.muted) {
      return;
    }
    for (const channel of FakeChannel.open) {
      if (channel !== this && channel.name === this.name) {
        setTimeout(() => {
          if (FakeChannel.open.has(channel)) {
            channel.onmessage?.({ data });
          }
        }, FakeChannel.delay);
      }
    }
  }

  close() {
    FakeChannel.open.delete(this);
  }

  static reset() {
    FakeChannel.open.clear();
    FakeChannel.delay = 0;
    FakeChannel.muted = null;
  }
}

// openTab は、同じ端末で開いたほかのタブの store を返す。
async function openTab(): Promise<Store> {
  vi.resetModules();

  return import('./store');
}

// stubTimeout は、AbortSignal.timeout を vi の時計で進める。
function stubTimeout() {
  vi.spyOn(AbortSignal, 'timeout').mockImplementation((ms) => {
    const controller = new AbortController();
    setTimeout(() => controller.abort(new DOMException('timed out', 'TimeoutError')), ms);

    return controller.signal;
  });
}

describe('ブラウザが受け取り終えた後の保存', () => {
  const lock = lockName('rec-1');
  let registrations: Map<string, FakeFetch>;

  beforeEach(() => {
    vi.useFakeTimers();
    stubTimeout();
    registrations = new Map();
    vi.stubGlobal('BroadcastChannel', FakeChannel);
    vi.stubGlobal('BackgroundFetchManager', class {});
    // Node の Request は、相対 URL を受け取らない。
    vi.stubGlobal(
      'Request',
      class {
        constructor(readonly url: string) {}
      },
    );
    stubBackgroundFetch(locks);
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
    FakeChannel.reset();
  });

  // stubBackgroundFetch は、Background Fetch の使えるブラウザの navigator にする。
  function stubBackgroundFetch(available: FakeLocks | undefined) {
    stubNavigator(available);
    const backgroundFetch = {
      fetch: async (id: string, [request]: { url: string }[]) =>
        new FakeFetch(registrations, request!.url, id),
      get: async (id: string) => registrations.get(id),
      getIds: async () => [...registrations.keys()],
    };
    Object.assign(navigator, {
      serviceWorker: { getRegistration: async () => ({ active: {}, backgroundFetch }) },
    });
  }

  // fetching は、ブラウザが今受け取っている登録を返す。
  const fetching = () => registrations.get(backgroundFetchId('rec-1'))!;

  // download は、録画 rec-1 の保存を始め、ブラウザが受け取り終えたところまで進める。result は、保存の結果が返るまで null。
  async function download() {
    const saving: { result: unknown } = { result: null };
    void store.saveRecording(source).then((result) => {
      saving.result = result;
    });
    await vi.advanceTimersByTimeAsync(10);
    fetching().settle();

    return saving;
  }

  // settle は、Service Worker に、受け取り fetched の終わり方 type を伝える。
  const settle = (type: string, fetched: FakeFetch) =>
    settleBackgroundFetch(
      { type, registration: fetched as unknown as BackgroundFetchRegistration },
      location.href,
    );

  // track は、保存を始め、結果が返ったら result に入れる。
  function track(tab: Store) {
    const saving: { result: unknown } = { result: null };
    void tab.saveRecording(source).then((result) => {
      saving.result = result;
    });

    return saving;
  }

  // work は、Service Worker に、最後に受け取り終えた録画を書かせる。1 秒に 1 バイトずつ、seconds 秒かけて書く。
  // notify が false なら、結果をページに通知しない。
  function work(seconds: number, { notify = true } = {}) {
    const worker: { message: SaveMessage | null } = { message: null };
    FakeChannel.muted = notify ? null : saveChannelName;
    let sent = 0;
    FakeFetch.settled!.body = new ReadableStream<Uint8Array>({
      async pull(controller) {
        if (sent === seconds) {
          controller.close();

          return;
        }
        await new Promise((resolve) => setTimeout(resolve, 1000));
        sent += 1;
        controller.enqueue(new Uint8Array([97]));
      },
    });
    void settle('backgroundfetchsuccess', FakeFetch.settled!).then((message) => {
      worker.message = message;
    });

    return worker;
  }

  test.each([
    { name: '通知を受け取れば', notify: true },
    { name: '通知を受け取れなくても', notify: false },
  ])('Service Worker が書いている間は失敗とせず、$name、保存し終えたら結果を返す', async (tt) => {
    const saving = await download();
    work(60, { notify: tt.notify });

    await vi.advanceTimersByTimeAsync(59_000);
    expect(saving.result).toBeNull();

    await vi.advanceTimersByTimeAsync(5_000);
    expect(saving.result).toEqual({ kind: 'saved', size: 60 });
  });

  test('Service Worker が書き始めるまでに間があっても、失敗とせずに待つ', async () => {
    const saving = await download();

    await vi.advanceTimersByTimeAsync(5_000);
    expect(saving.result).toBeNull();

    work(3);
    await vi.advanceTimersByTimeAsync(5_000);
    expect(saving.result).toEqual({ kind: 'saved', size: 3 });
  });

  test('Service Worker が書き始めないままなら、失敗を返し、途中の記録を消す', async () => {
    const saving = await download();

    await vi.advanceTimersByTimeAsync(60_000);

    expect(saving.result).toEqual({ kind: 'error', reason: 'failed' });
    expect(recordings.children.has('rec-1')).toBe(false);
  });

  test('通知を受け取れないまま Service Worker がディレクトリを消していれば、待たずに失敗を返す', async () => {
    const saving = await download();
    await recordings.removeEntry('rec-1');

    await vi.advanceTimersByTimeAsync(2_500);

    expect(saving.result).toEqual({ kind: 'error', reason: 'failed' });
  });

  test('Web Locks のないブラウザでは、書いている途中かを見分けられないので、登録が消えたら結果を決める', async () => {
    stubBackgroundFetch(undefined);
    const saving = await download();

    await vi.advanceTimersByTimeAsync(2_500);

    expect(saving.result).toEqual({ kind: 'error', reason: 'failed' });
  });

  test('Service Worker が書き始める前に、ほかのタブが一覧を読み直しても、途中の記録を消さない', async () => {
    const saving = await download();
    const other = await openTab();

    await other.refreshOfflineRecordings();
    work(3);
    await vi.advanceTimersByTimeAsync(5_000);

    expect(saving.result).toEqual({ kind: 'saved', size: 3 });
  });

  test('Service Worker が書き始めないまま残った途中の記録は、一覧を読み直したタブが、後で消す', async () => {
    await download();
    const other = await openTab();
    // 保存を始めたタブは閉じ、ほかのタブだけが残る。閉じたタブのタイマーが残ると、そのタブが消してしまう。
    FakeChannel.open.clear();
    vi.clearAllTimers();

    await other.refreshOfflineRecordings();
    expect(recordings.children.has('rec-1')).toBe(true);

    await vi.advanceTimersByTimeAsync(60_000);
    expect(recordings.children.has('rec-1')).toBe(false);
  });

  test('Service Worker が書き始める前に、ほかのタブで同じ録画を保存しようとしても、受け取ったものを失わない', async () => {
    const saving = await download();
    const other = await openTab();

    expect(await other.saveRecording(source)).toEqual({ kind: 'error', reason: 'busy' });
    work(3);
    await vi.advanceTimersByTimeAsync(5_000);

    expect(saving.result).toEqual({ kind: 'saved', size: 3 });
  });

  test('字幕のフォントを読む間にタブを読み直しても、すぐに保存し直せる', async () => {
    let fontRequested = false;
    fetchFont = () => {
      fontRequested = true;

      return new Promise(() => {});
    };
    void store.saveRecording(source);
    await vi.waitFor(() => expect(fontRequested).toBe(true));
    // 読み直したページは、前のページのロックが空いた後に、一覧を読み直してから保存する。
    locks.held.clear();
    fetchFont = () => Promise.resolve(new Response('font'));
    const reloaded = await openTab();
    await reloaded.refreshOfflineRecordings();
    const saving = track(reloaded);
    await vi.advanceTimersByTimeAsync(10);

    expect(saving.result).toBeNull();
    fetching().settle();
    work(3);
    await vi.advanceTimersByTimeAsync(5_000);
    expect(saving.result).toEqual({ kind: 'saved', size: 3 });
  });

  describe('Service Worker が書いている途中でブラウザが終了した後', () => {
    let reopened: Store;

    beforeEach(async () => {
      const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
      directory.put('video.m2ts', '');
      directory.put(
        'pending.json',
        JSON.stringify({
          ...JSON.parse(pendingOf(null)),
          mode: 'background',
          startedAt: new Date().toISOString(),
        }),
      );
      reopened = await openTab();
    });

    test('一覧を読み直したら、書きかけの残りをすぐに消す', async () => {
      await reopened.refreshOfflineRecordings();

      expect(recordings.children.has('rec-1')).toBe(false);
    });

    test('待たずに、同じ録画を保存し直せる', async () => {
      const saving = track(reopened);
      await vi.advanceTimersByTimeAsync(10);

      expect(saving.result).toBeNull();
      fetching().settle();
      work(3);
      await vi.advanceTimersByTimeAsync(5_000);
      expect(saving.result).toEqual({ kind: 'saved', size: 3 });
    });
  });

  test('保存を始めるまでの間に、ほかのタブが同じ録画の受け取りを始めたら、消さずにその進み具合を追う', async () => {
    let other!: FakeFetch;
    // このタブが、受け取りの登録がないことを確認してから、ロックを取るまでの間に、ほかのタブが受け取りを始める。
    const request = locks.request.bind(locks);
    vi.spyOn(locks, 'request').mockImplementationOnce(async (...args) => {
      const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
      directory.put(
        'pending.json',
        JSON.stringify({ ...JSON.parse(pendingOf(null)), mode: 'background' }),
      );
      other = new FakeFetch(registrations);

      return request(...args);
    });
    const saving: { result: unknown } = { result: null };
    void store.saveRecording(source).then((result) => {
      saving.result = result;
    });
    await vi.advanceTimersByTimeAsync(10);

    expect(registrations.get(other.id)).toBe(other);
    other.settle();
    work(3);
    await vi.advanceTimersByTimeAsync(5_000);
    expect(saving.result).toEqual({ kind: 'saved', size: 3 });
  });

  test('通知を受け取れず、結果を確認している間に Service Worker が書き終えても、失敗と取り違えない', async () => {
    const saving = await download();
    const directory = await recordings.getDirectoryHandle('rec-1');
    // 途中の記録を読むために開くところで、Service Worker が書き終える。
    const hook = async (name: string) => {
      if (name !== 'pending.json') {
        directory.onOpen = hook;

        return;
      }
      const { saveId } = JSON.parse((directory.children.get('pending.json') as FakeFile).content)
        .meta as OfflineMeta;
      directory.put('video.m2ts', 'abc');
      directory.put('meta.json', JSON.stringify({ ...JSON.parse(metaOf('rec-1')), saveId }));
      await directory.removeEntry('pending.json');
    };
    directory.onOpen = hook;

    await vi.advanceTimersByTimeAsync(2_500);

    expect(saving.result).toEqual({ kind: 'saved', size: 3 });
  });

  test('Service Worker が書いている途中で中止したら、書き終えるのを待たずに止め、何も残さない', async () => {
    const saving = await download();
    const worker = work(60);
    await vi.advanceTimersByTimeAsync(1_500);

    store.cancelSave('rec-1');
    await vi.advanceTimersByTimeAsync(3_000);

    expect(saving.result).toEqual({ kind: 'canceled' });
    expect(worker.message).toMatchObject({ kind: 'canceled', id: 'rec-1' });
    expect(recordings.children.has('rec-1')).toBe(false);
    await vi.advanceTimersByTimeAsync(120_000);
    expect(recordings.children.has('rec-1')).toBe(false);
  });

  test('Service Worker が書き始める前に中止したら、後で書き始めても、何も残さない', async () => {
    const saving = await download();

    store.cancelSave('rec-1');
    await vi.advanceTimersByTimeAsync(100);
    expect(saving.result).toEqual({ kind: 'canceled' });
    const worker = work(3);
    await vi.advanceTimersByTimeAsync(10_000);

    // 失敗と通知すると、同じ保存を追っているほかのタブが、保存できなかったと出す。
    expect(worker.message).toMatchObject({ kind: 'canceled', id: 'rec-1' });
    expect(recordings.children.has('rec-1')).toBe(false);
  });

  test('中止の処理を待つ間に Service Worker が書き終えたら、保存し終えた録画を消し、中止を返す', async () => {
    const saving = await download();
    let abort = () => {};
    vi.spyOn(FakeFetch.settled!, 'abort').mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          abort = () => resolve(false);
        }),
    );

    store.cancelSave('rec-1');
    work(1);
    await vi.advanceTimersByTimeAsync(1_100);
    expect((await recordings.getDirectoryHandle('rec-1')).children.has('meta.json')).toBe(true);
    abort();
    await vi.advanceTimersByTimeAsync(5_000);

    expect(saving.result).toEqual({ kind: 'canceled' });
    expect(recordings.children.has('rec-1')).toBe(false);
  });

  test('Service Worker が書いている途中ですべて消したら、書き終えるのを待たずに止め、何も残さない', async () => {
    await download();
    work(60);
    await vi.advanceTimersByTimeAsync(1_500);
    const other = await openTab();
    let removed = false;

    void other.removeAllOfflineRecordings().then(() => {
      removed = true;
    });
    await vi.advanceTimersByTimeAsync(3_000);

    expect(removed).toBe(true);
    expect([...recordings.children.keys()]).toEqual([]);
    await vi.advanceTimersByTimeAsync(120_000);
    expect([...recordings.children.keys()]).toEqual([]);
  });

  test('保存の情報を書いている間にすべて消しても、何も残さない', async () => {
    await download();
    const directory = await recordings.getDirectoryHandle('rec-1');
    const other = await openTab();
    // 情報 (meta.json) を書くために開くところまで、Service Worker を進めてから消す。
    const removing: Promise<void>[] = [];
    const hook = (name: string) => {
      if (name === 'meta.json') {
        removing.push(other.removeAllOfflineRecordings());
      } else {
        directory.onOpen = hook;
      }
    };
    directory.onOpen = hook;
    work(1);

    await vi.advanceTimersByTimeAsync(20_000);
    await Promise.all(removing);

    expect(removing).toHaveLength(1);
    expect([...recordings.children.keys()]).toEqual([]);
  });

  const startedAt = async () =>
    JSON.parse(
      await (
        await (
          await (await recordings.getDirectoryHandle('rec-1')).getFileHandle('pending.json')
        ).getFile()
      ).text(),
    ).startedAt as string;

  test.each([
    { name: '一覧を読み直しても', act: (tab: Store) => tab.refreshOfflineRecordings() },
    { name: '同じ録画を保存しようとしても', act: (tab: Store) => tab.saveRecording(source) },
  ])(
    '受け取りを頼む前に保存を拾おうとしたタブが、受け取り終えた後に$name、受け取ったものを失わない',
    async (tt) => {
      const release: (() => void)[] = [];
      fetchFont = () =>
        new Promise((resolve) => {
          release.push(() => resolve(new Response('font')));
        });
      const saving = track(store);
      await vi.advanceTimersByTimeAsync(10);
      const other = await openTab();
      expect(await other.resumeUnfinishedSaves()).toEqual([]);
      for (const resolve of release) {
        resolve();
      }
      await vi.advanceTimersByTimeAsync(60_000);

      fetching().settle();
      await tt.act(other);
      work(3);
      await vi.advanceTimersByTimeAsync(5_000);

      expect(saving.result).toEqual({ kind: 'saved', size: 3 });
    },
  );

  test('受け取っている途中に登録を読めないことがあっても、受け取り終えたとみなさず、受け取ったものを失わない', async () => {
    const saving = track(store);
    await vi.advanceTimersByTimeAsync(10);
    const other = await openTab();
    vi.spyOn(registrations, 'get').mockImplementationOnce(() => {
      throw new DOMException('failed', 'InvalidStateError');
    });
    await other.refreshOfflineRecordings();
    await vi.advanceTimersByTimeAsync(60_000);

    fetching().settle();
    await other.refreshOfflineRecordings();
    work(3);
    await vi.advanceTimersByTimeAsync(5_000);

    expect(saving.result).toEqual({ kind: 'saved', size: 3 });
  });

  test('ほかのタブの受け取りを追い始める前に中止したら、中止を返す', async () => {
    track(await openTab());
    await vi.advanceTimersByTimeAsync(10);

    const fetched = fetching();
    const saving = track(store);
    store.cancelSave('rec-1');
    await vi.advanceTimersByTimeAsync(10);
    expect(registrations.size).toBe(0);
    await settle('backgroundfetchabort', fetched);
    await vi.advanceTimersByTimeAsync(10);

    expect(saving.result).toEqual({ kind: 'canceled' });
    expect(store.isSaving('rec-1')).toBe(false);
  });

  test('受け取りを頼み終えて、追い始めるまでの間に中止したら、受け取りを止める', async () => {
    const request = locks.request.bind(locks);
    vi.spyOn(locks, 'request').mockImplementationOnce(async (...args) => {
      const started = await request(...args);
      store.cancelSave('rec-1');

      return started;
    });

    track(store);
    await vi.advanceTimersByTimeAsync(10);

    expect(registrations.size).toBe(0);
  });

  test('中止した保存の、遅れて終わった確認が、保存し直した録画を消さない', async () => {
    const saving = await download();
    const directory = await recordings.getDirectoryHandle('rec-1');
    // 結果の確認を、途中の記録を開くところで止めておく。
    let release = () => {};
    const hook = (name: string) => {
      if (name !== 'pending.json') {
        directory.onOpen = hook;

        return;
      }

      return new Promise<void>((resolve) => {
        release = resolve;
      });
    };
    directory.onOpen = hook;
    await vi.advanceTimersByTimeAsync(2_100);
    store.cancelSave('rec-1');
    await vi.advanceTimersByTimeAsync(10);
    expect(saving.result).toEqual({ kind: 'canceled' });

    const again = track(store);
    await vi.advanceTimersByTimeAsync(10);
    release();
    await vi.advanceTimersByTimeAsync(10);
    fetching().settle();
    work(3);
    await vi.advanceTimersByTimeAsync(5_000);

    expect(again.result).toEqual({ kind: 'saved', size: 3 });
  });

  test('中止した保存の、遅れて終わった中止の処理が、保存し直して終えた録画を消さない', async () => {
    const saving = await download();
    // 受け取りを止める呼び出しが返る前に、Service Worker が、取りやめたと通知する。
    let release = () => {};
    vi.spyOn(FakeFetch.prototype, 'abort').mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          release = () => resolve(false);
        }),
    );
    store.cancelSave('rec-1');
    await recordings.removeEntry('rec-1');
    await settle('backgroundfetchabort', FakeFetch.settled!);
    await vi.advanceTimersByTimeAsync(10);
    expect(saving.result).toEqual({ kind: 'canceled' });

    const again = track(store);
    await vi.advanceTimersByTimeAsync(10);
    fetching().settle();
    work(3);
    await vi.advanceTimersByTimeAsync(5_000);

    expect(again.result).toEqual({ kind: 'saved', size: 3 });
    release();
    await vi.advanceTimersByTimeAsync(10);
    expect(recordings.children.has('rec-1')).toBe(true);
  });

  test('中止した保存を消すのを待つ間に、ほかのタブが保存し直したら、新しい保存は消さない', async () => {
    const saving = await download();
    // 受け取りを止める呼び出しが返る前に、ほかのタブがすべて消し、保存し直す。
    let release = () => {};
    vi.spyOn(FakeFetch.prototype, 'abort').mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          release = () => resolve(false);
        }),
    );
    store.cancelSave('rec-1');
    await recordings.removeEntry('rec-1');
    const again = track(await openTab());
    await vi.advanceTimersByTimeAsync(10);
    const current = await startedAt();

    release();
    await vi.advanceTimersByTimeAsync(10);

    expect(saving.result).toEqual({ kind: 'canceled' });
    expect(await startedAt()).toBe(current);
    fetching().settle();
    work(3);
    await vi.advanceTimersByTimeAsync(5_000);
    expect(again.result).toEqual({ kind: 'saved', size: 3 });
  });

  test.each([
    { name: '受け取っている途中なら', wait: 5_000, finishes: false },
    { name: '次の確認までに保存し終えていれば', wait: 0, finishes: true },
  ])(
    '中止の通知が届かないまま、ほかのタブが保存し直して$name、中止を返し、新しい保存は消さない',
    async ({ wait, finishes }) => {
      const saving = track(store);
      await vi.advanceTimersByTimeAsync(10);
      const old = fetching();
      await store.removeAllOfflineRecordings();
      const again = track(await openTab());
      await vi.advanceTimersByTimeAsync(10);
      // Service Worker が中止を片付けても、通知は届かない。
      FakeChannel.muted = saveChannelName;
      await settle('backgroundfetchabort', old);

      await vi.advanceTimersByTimeAsync(wait);
      if (!finishes) {
        expect(saving.result).toEqual({ kind: 'canceled' });
      }
      fetching().settle();
      work(1);
      await vi.advanceTimersByTimeAsync(10_000);

      expect(saving.result).toEqual({ kind: 'canceled' });
      expect(again.result).toEqual({ kind: 'saved', size: 1 });
      expect(recordings.children.has('rec-1')).toBe(true);
    },
  );

  test.each(['backgroundfetchabort', 'backgroundfetchsuccess', 'backgroundfetchfail'])(
    '前の受け取りの %s が遅れて届いても、保存し直した録画を消さず、その保存の結果にしない',
    async (type) => {
      track(store);
      await vi.advanceTimersByTimeAsync(10);
      const old = fetching();
      await store.removeAllOfflineRecordings();
      const again = track(await openTab());
      await vi.advanceTimersByTimeAsync(10);
      const current = await startedAt();

      await settle(type, old);
      await vi.advanceTimersByTimeAsync(10);

      expect(await startedAt()).toBe(current);
      expect(again.result).toBeNull();
    },
  );

  test.each(['backgroundfetchabort', 'backgroundfetchsuccess'])(
    '前の受け取りの %s が遅れて届いても、保存し終えた録画を消さない',
    async (type) => {
      const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
      directory.put('video.m2ts', 'abc');
      directory.put('meta.json', metaOf('rec-1'));

      await settle(type, new FakeFetch(registrations));

      expect(directory.children.has('meta.json')).toBe(true);
      expect(recordings.children.has('rec-1')).toBe(true);
    },
  );

  test.each(['backgroundfetchabort', 'backgroundfetchsuccess', 'backgroundfetchfail'])(
    '前の受け取りの %s が、保存し直した受け取りを終えてから書き始めるまでの間に届いても、新しい保存を続ける',
    async (type) => {
      track(store);
      await vi.advanceTimersByTimeAsync(10);
      const old = fetching();
      old.body = 'old recording';
      await store.removeAllOfflineRecordings();
      const again = track(await openTab());
      await vi.advanceTimersByTimeAsync(10);
      fetching().settle();

      await settle(type, old);
      work(1);
      await vi.advanceTimersByTimeAsync(5_000);

      expect(again.result).toEqual({ kind: 'saved', size: 1 });
      expect(recordings.children.has('rec-1')).toBe(true);
    },
  );

  test('すべて消した通知が、ほかのタブで保存し直して終えた後に届いても、新しい録画を消さない', async () => {
    const saving = track(store);
    await vi.advanceTimersByTimeAsync(10);
    const other = await openTab();
    FakeChannel.delay = 1_500;
    await other.removeAllOfflineRecordings();
    const again = track(other);
    await vi.advanceTimersByTimeAsync(10);
    fetching().settle();
    work(1);
    await vi.advanceTimersByTimeAsync(10_000);

    expect(saving.result).toEqual({ kind: 'canceled' });
    expect(again.result).toEqual({ kind: 'saved', size: 1 });
    expect(recordings.children.has('rec-1')).toBe(true);
  });

  test('中止している間に Service Worker が書くのに失敗し、ほかのタブが保存し直して終えても、新しい録画を消さない', async () => {
    const saving = await download();
    const old = FakeFetch.settled!;
    let release = () => {};
    vi.spyOn(old, 'abort').mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          release = () => resolve(false);
        }),
    );
    store.cancelSave('rec-1');
    old.status = 500;
    await settle('backgroundfetchfail', old);
    const again = track(await openTab());
    await vi.advanceTimersByTimeAsync(10);
    fetching().settle();
    work(1);
    await vi.advanceTimersByTimeAsync(1_500);
    expect(again.result).toEqual({ kind: 'saved', size: 1 });

    release();
    await vi.advanceTimersByTimeAsync(5_000);

    expect(saving.result).toEqual({ kind: 'canceled' });
    expect(recordings.children.has('rec-1')).toBe(true);
  });

  // 更新した後も、開いているタブがすべて閉じるまで、前のバージョンの Service Worker が有効である。登録の ID から録画の ID を読み、
  // 受け取ったものの URL が途中の記録の URL と同じものを書く。
  test('前のバージョンの Service Worker も書けるように、受け取りを頼む', async () => {
    track(store);
    await vi.advanceTimersByTimeAsync(10);

    const directory = await recordings.getDirectoryHandle('rec-1');
    const pending = await (await (await directory.getFileHandle('pending.json')).getFile()).text();
    expect([...registrations.keys()]).toEqual(['kotatsu-offline:rec-1']);
    expect(fetching().url).toBe(JSON.parse(pending).streamUrl);
  });

  test('途中の記録のない受け取りが残っていれば、止めてから保存し直す', async () => {
    const orphan = new FakeFetch(registrations);

    const saving = track(store);
    await vi.advanceTimersByTimeAsync(10);

    expect(orphan.result).toBe('failure');
    fetching().settle();
    work(1);
    await vi.advanceTimersByTimeAsync(5_000);
    expect(saving.result).toEqual({ kind: 'saved', size: 1 });
  });

  // legacyDownload は、保存ごとの ID を付けていなかったバージョンが始めた受け取りを置く。
  async function legacyDownload() {
    const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
    const background = JSON.stringify({ ...JSON.parse(pendingOf(null)), mode: 'background' });
    directory.put('pending.json', background);

    return new FakeFetch(registrations);
  }

  test.each([
    {
      name: '一覧から拾って',
      act: async () => (await store.resumeUnfinishedSaves())[0]!.saving,
    },
    { name: 'もう一度保存しようとして', act: () => store.saveRecording(source) },
  ])('前のバージョンが始めた受け取りを、$name、重ねて始めずに保存し終える', async (tt) => {
    const fetched = await legacyDownload();
    const saving: { result: unknown } = { result: null };
    void tt.act().then((result) => {
      saving.result = result;
    });
    await vi.advanceTimersByTimeAsync(10);
    expect([...registrations.values()]).toEqual([fetched]);

    fetched.settle();
    await store.refreshOfflineRecordings();
    work(1);
    await vi.advanceTimersByTimeAsync(5_000);

    expect(saving.result).toEqual({ kind: 'saved', size: 1 });
    expect(store.savedOfflineRecordings().map((meta) => meta.id)).toEqual(['rec-1']);
  });

  test('前のバージョンが始めた受け取りを、書き始める前に中止したら、何も残さない', async () => {
    const fetched = await legacyDownload();
    const saving = track(store);
    await vi.advanceTimersByTimeAsync(10);
    fetched.settle();

    store.cancelSave('rec-1');
    await vi.advanceTimersByTimeAsync(100);

    expect(saving.result).toEqual({ kind: 'canceled' });
    expect(recordings.children.has('rec-1')).toBe(false);
  });

  test('前のバージョンが保存し終えた録画は、後の保存の遅れた中止では消さず、一覧から消せる', async () => {
    const saving = await download();
    await recordings.removeEntry('rec-1');
    const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
    directory.put('video.m2ts', 'abc');
    directory.put('meta.json', metaOf('rec-1'));

    store.cancelSave('rec-1');
    await vi.advanceTimersByTimeAsync(5_000);
    expect(saving.result).toEqual({ kind: 'canceled' });
    expect(store.savedOfflineRecordings().map((meta) => meta.id)).toEqual(['rec-1']);

    await store.removeOfflineRecording('rec-1');
    expect(recordings.children.has('rec-1')).toBe(false);
  });

  test('保存を始めるまでの間に、Service Worker が同じ録画を保存し終えたら、消さずに保存できたと返す', async () => {
    const request = locks.request.bind(locks);
    vi.spyOn(locks, 'request').mockImplementationOnce(async (...args) => {
      const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
      directory.put('video.m2ts', 'abc');
      directory.put('meta.json', metaOf('rec-1'));

      return request(...args);
    });

    const saving = track(store);
    await vi.advanceTimersByTimeAsync(10);

    expect(saving.result).toEqual({ kind: 'saved', size: 3 });
    expect(registrations.size).toBe(0);
  });

  test('続きから保存しようと待っている間に、ほかのタブがブラウザに受け取らせ始めたら、続きを書かない', async () => {
    const directory = await recordings.getDirectoryHandle('rec-1', { create: true });
    directory.put('pending.json', pendingOf(10));
    locks.held.add(lock);
    const [save] = await store.resumeUnfinishedSaves();
    const background = JSON.stringify({ ...JSON.parse(pendingOf(null)), mode: 'background' });
    directory.put('pending.json', background);
    new FakeFetch(registrations);
    locks.held.delete(lock);
    await vi.advanceTimersByTimeAsync(10);

    expect(await save!.saving).toEqual({ kind: 'running' });
    expect(directory.children.has('video.m2ts')).toBe(false);
  });

  test('古い一覧から端末の録画を消しても、ほかのタブが保存し直している途中のものは消さない', async () => {
    const again = track(await openTab());
    await vi.advanceTimersByTimeAsync(10);

    await store.removeOfflineRecording('rec-1');
    fetching().settle();
    work(3);
    await vi.advanceTimersByTimeAsync(5_000);

    expect(again.result).toEqual({ kind: 'saved', size: 3 });
  });

  test('ロックを放さない保存があっても、すべて消す操作は待ち続けない', async () => {
    await download();
    locks.held.add(lock);
    const other = await openTab();
    let removed = false;

    void other.removeAllOfflineRecordings().then(() => {
      removed = true;
    });
    await vi.advanceTimersByTimeAsync(10_000);

    expect(removed).toBe(true);
    expect(recordings.children.has('rec-1')).toBe(false);
  });
});

test('ほかのタブが受け取って書いている録画も、すべて消した後に保存し終えたことにしない', async () => {
  // 保存は字幕のフォントを読むところで止めておく。
  const release: (() => void)[] = [];
  fetchFont = () =>
    new Promise((resolve) => {
      release.push(() => resolve(new Response('font')));
    });
  const saving = store.saveRecording(source);
  await vi.waitFor(() => expect(release).toHaveLength(2));
  // 途中の記録だけを消せたところ (映像のファイルが開いていると、ディレクトリは消せない) から、保存を続けさせる。
  await (await recordings.getDirectoryHandle('rec-1')).removeEntry('pending.json');
  for (const resolve of release) {
    resolve();
  }

  expect(await saving).toEqual({ kind: 'canceled' });
  expect(recordings.children.has('rec-1')).toBe(false);
});

describe('ほかのタブが受け取って書いている間に、すべて消す', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.stubGlobal('BroadcastChannel', FakeChannel);
    stubTimeout();
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
    FakeChannel.reset();
  });

  // stubSlowStream は、応答を返すまでに wait 秒かかり、1 秒に 1 バイトずつ、10 バイトを返す配信にする。
  // failAt を渡すと、そのバイト数を返したところで回線が切れる。中止されたら、どこでも例外になる。
  function stubSlowStream(wait: number, failAt = Number.POSITIVE_INFINITY) {
    const second = (signal: AbortSignal, seconds: number) =>
      new Promise<void>((resolve, reject) => {
        signal.throwIfAborted();
        setTimeout(resolve, seconds * 1000);
        signal.addEventListener('abort', () => reject(signal.reason as Error));
      });
    vi.stubGlobal('fetch', async (input: string, init: RequestInit) => {
      if (input !== streamUrl) {
        return fetchFont(init);
      }
      const signal = init.signal!;
      await second(signal, wait);
      let sent = 0;
      const body = new ReadableStream<Uint8Array>(
        {
          async pull(controller) {
            if (sent === failAt) {
              throw new TypeError('network error');
            }
            if (sent === 10) {
              controller.close();

              return;
            }
            await second(signal, 1);
            sent += 1;
            controller.enqueue(new Uint8Array([97]));
          },
        },
        { highWaterMark: 0 },
      );

      return new Response(body, { headers: { 'Content-Length': '10' } });
    });
  }

  test.each([
    { name: '応答を待っている', wait: 3 },
    { name: '映像を受け取っている', wait: 0 },
  ])('$name 保存を、受け取り終えるのを待たずに止め、何も残さない', async (tt) => {
    stubSlowStream(tt.wait);
    let result: unknown = null;
    void store.saveRecording(source).then((saved) => {
      result = saved;
    });
    await vi.advanceTimersByTimeAsync(1_500);
    const other = await openTab();
    let removed = false;

    void other.removeAllOfflineRecordings().then(() => {
      removed = true;
    });
    await vi.advanceTimersByTimeAsync(1_000);

    expect(removed).toBe(true);
    expect(result).toEqual({ kind: 'canceled' });
    await vi.advanceTimersByTimeAsync(60_000);
    expect([...recordings.children.keys()]).toEqual([]);
  });

  test('途中の記録を消された後に回線が切れたら、続きから保存できると返さずに、中止にする', async () => {
    stubSlowStream(0, 3);
    let result: unknown = null;
    void store.saveRecording(source).then((saved) => {
      result = saved;
    });
    await vi.advanceTimersByTimeAsync(1_500);
    await (await recordings.getDirectoryHandle('rec-1')).removeEntry('pending.json');

    await vi.advanceTimersByTimeAsync(5_000);

    expect(result).toEqual({ kind: 'canceled' });
    expect(recordings.children.has('rec-1')).toBe(false);
  });
});
