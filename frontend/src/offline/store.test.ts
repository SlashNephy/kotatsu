import { renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { broadcastExtendedFontUrl, broadcastFontUrl } from '../yunomi/broadcastFont';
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

    return { text: async () => text };
  }

  async createWritable() {
    if (this.parent.removed) {
      throw notFound();
    }
    const parts: string[] = [];
    const decoder = new TextDecoder();
    const commit = () => {
      if (this.parent.removed) {
        throw notFound();
      }
      this.content = parts.join('');
    };
    const stream = new WritableStream<Uint8Array>({
      write: (chunk) => {
        parts.push(decoder.decode(chunk));
      },
      close: commit,
    });

    return Object.assign(stream, {
      write: async (text: string) => {
        parts.push(text);
      },
      close: async () => commit(),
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
    options: { ifAvailable?: boolean },
    callback: (lock: { name: string } | null) => Promise<T> | T,
  ): Promise<T> {
    if (this.held.has(name)) {
      if (!options.ifAvailable) {
        throw new Error('waiting for a lock is not supported');
      }

      return callback(null);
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
