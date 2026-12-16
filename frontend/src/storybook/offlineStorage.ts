// 端末への保存 (設計書 7.8) の Story で、端末の保存先 (navigator.storage) をメモリの上の偽物に差し替える部品 (#2056、#2835)。
// 保存した録画があるとき、保存している途中、保存に失敗したときの画面を作る。
import {
  cancelSave,
  dismissSaveError,
  lockName,
  refreshOfflineRecordings,
  saveRecording,
  type SaveError,
  type SaveSource,
} from '../offline/store';
import { replaceProperty } from './conditions';

// SavedRecording は、偽物の保存先に保存しておく録画。
export type SavedRecording = {
  id: string;
  name: string;
  serviceName: string;
  startAt: string;
  size: number;
  // recordedUntil は、録り終えた時刻。なければ startAt と同じにする (一覧には出ない)。
  recordedUntil?: string;
  // video は、保存した映像。再生しない Story では渡さない。
  video?: Blob;
};

// metaText は、保存した録画の情報 (meta.json) の本文。
const metaText = (recording: SavedRecording) =>
  JSON.stringify({
    version: 1,
    id: recording.id,
    name: recording.name,
    serviceName: recording.serviceName,
    startAt: recording.startAt,
    size: recording.size,
    endAt: recording.recordedUntil ?? recording.startAt,
    recordedFrom: recording.startAt,
    recordedUntil: recording.recordedUntil ?? recording.startAt,
    gaps: [],
    jikkyo: false,
    timeZone: 'Asia/Tokyo',
    savedAt: '2026-11-21T00:00:00+09:00',
  });

// Writes は、モックの保存先への書き込みを、片付けまで待たせる。片付けで待っている書き込みを終え、以後の書き込みは待たせない。
// pipeTo は、中断されても、読んだ分を書き終えるまで書き込み先を中断しないので、書き込みを終わらせないと、
// 保存が終わらず、次の Story の beforeEach が片付けを待ったまま止まる。
type Writes = { wait: () => Promise<void>; finish: () => void };

function createWrites(): Writes {
  let finished = false;
  const waiting = new Set<() => void>();

  return {
    wait: () =>
      finished
        ? Promise.resolve()
        : new Promise<void>((resolve) => {
            waiting.add(resolve);
          }),
    finish: () => {
      finished = true;
      for (const resolve of waiting) {
        resolve();
      }
      waiting.clear();
    },
  };
}

// fakeDirectory は、files の本文を持つ、録画のディレクトリの偽物。書き込みは、writes を終えるまで待つ (保存している途中を見せる)。
function fakeDirectory(files: Map<string, string | Blob>, writes: Writes) {
  return {
    kind: 'directory' as const,
    getFileHandle: (name: string, options?: { create?: boolean }) => {
      const text = files.get(name);
      if (text === undefined && options?.create !== true) {
        return Promise.reject(new DOMException('not found', 'NotFoundError'));
      }

      return Promise.resolve({
        kind: 'file' as const,
        getFile: () => Promise.resolve(new File([text ?? ''], name)),
        createWritable: () =>
          Promise.resolve(new WritableStream<Uint8Array>({ write: () => writes.wait() })),
      });
    },
  };
}

type StorageOptions = {
  // persisted は、保存の永続化が許されたか。
  persisted?: boolean;
  // quota は、端末の保存先の上限 (バイト)。
  quota?: number;
  // hanging は、release を呼ぶまでディレクトリを開けない録画 (保存を始めた直後の、大きさの分からない状態を見せる)。
  hanging?: string | undefined;
};

// usage は、端末の保存先の偽物で、使っている量 (バイト)。
const usage = 4_050_000_000;

// fakeStorage は、端末の保存先 (navigator.storage) の偽物。saved を保存した録画として返す。書き込みは、release を呼ぶまで終えない。
function fakeStorage(
  saved: SavedRecording[],
  { persisted = true, quota = 64_000_000_000, hanging }: StorageOptions = {},
) {
  const writes = createWrites();
  const directories = new Map(
    saved.map((recording) => [
      recording.id,
      fakeDirectory(
        new Map<string, string | Blob>([
          ['meta.json', metaText(recording)],
          ...(recording.video === undefined ? [] : [['video.m2ts', recording.video] as const]),
        ]),
        writes,
      ),
    ]),
  );
  let release = () => {};
  const root = {
    entries: async function* () {
      yield* directories;
    },
    getDirectoryHandle: (name: string) => {
      if (name === hanging) {
        return new Promise<never>((_, reject) => {
          release = () => reject(new DOMException('aborted', 'AbortError'));
        });
      }
      const directory = directories.get(name) ?? fakeDirectory(new Map(), writes);
      directories.set(name, directory);

      return Promise.resolve(directory);
    },
    removeEntry: (name: string) => {
      directories.delete(name);

      return Promise.resolve();
    },
  };

  return {
    storage: {
      getDirectory: () => Promise.resolve({ getDirectoryHandle: () => Promise.resolve(root) }),
      persisted: () => Promise.resolve(persisted),
      persist: () => Promise.resolve(persisted),
      estimate: () => Promise.resolve({ usage, quota }),
    },
    release: () => {
      release();
      writes.finish();
    },
  };
}

// settling は、前の Story の片付けで読み直している一覧。一覧はモジュールに持つので、読み直し終えてから次の保存先に替える。
// 待たないと、前の Story の読み直しが、次の Story の一覧を後から上書きする。
let settling: Promise<unknown> = Promise.resolve();
const reread = () => refreshOfflineRecordings().catch(() => {});

// rereadSaved は、前の Story の片付けを待ってから、Storybook を開いたブラウザに保存した録画を読み直す。
export async function rereadSaved() {
  await settling;
  await reread();
}

// withFakeStorage は、端末の保存先を偽物にして、一覧を読み直す。片付けで、元の保存先に戻して読み直す。
export async function withFakeStorage(saved: SavedRecording[], options: StorageOptions = {}) {
  await settling;
  const { storage } = fakeStorage(saved, options);
  const restore = replaceProperty(navigator, 'storage', storage);
  await reread();

  return () => {
    restore();
    settling = reread();
  };
}

// savingSource は、streamUrl の映像を、録画 id として保存するときの情報。
const savingSource = (id: string, streamUrl: string): SaveSource => ({
  id,
  name: '保存している録画',
  serviceName: 'デモ総合',
  startAt: '2026-11-21T21:00:00+09:00',
  endAt: '2026-11-21T22:00:00+09:00',
  recordedFrom: '2026-11-21T21:00:00+09:00',
  recordedUntil: '2026-11-21T22:00:00+09:00',
  gaps: [],
  streamUrl,
  jikkyoCommentsUrl: null,
  files: [],
});

// withSaving は、端末の保存先を偽物にして、録画 id を保存し始める。保存は、片付けで止めるまで終わらない。
// started なら、映像を読み始めたところで止める (大きさが分かる)。そうでなければ、読み始める前で止める。
export async function withSaving(
  id: string,
  { saved = [], started = true }: { saved?: SavedRecording[]; started?: boolean } = {},
) {
  await settling;
  const { storage, release } = fakeStorage(saved, { hanging: started ? undefined : id });
  const restore = replaceProperty(navigator, 'storage', storage);
  // 映像は、同じオリジンの blob: の URL から読ませる (デモの応答の外なので、そのまま届く)。
  const video = URL.createObjectURL(new Blob([new Uint8Array(8_000_000)]));
  await reread();
  const saving = saveRecording(savingSource(id, video));

  // 保存を止め、止まっている処理を進めてから、元の保存先に戻す。保存を終えてから、元の保存先で読み直す。
  return () => {
    cancelSave(id);
    release();
    URL.revokeObjectURL(video);
    restore();
    settling = saving.catch(() => {}).then(reread);
  };
}

// withSaveError は、端末の保存先を偽物にして、録画 id の保存を reason で失敗させる。
export async function withSaveError(id: string, reason: SaveError) {
  await settling;
  const { storage } = fakeStorage([], reason === 'quota' ? { quota: usage } : {});
  const restore = replaceProperty(navigator, 'storage', storage);
  const video = URL.createObjectURL(new Blob([new Uint8Array(1_000)]));
  if (reason === 'failed') {
    // 手放した URL は読めないので、映像の読み込みに失敗する。
    URL.revokeObjectURL(video);
  }
  // unlock は、ほかのタブの代わりに取った、録画のロックを手放す。
  let unlock = () => {};
  if (reason === 'busy') {
    await new Promise<void>((taken) => {
      void navigator.locks.request(lockName(id), () => {
        taken();

        return new Promise<void>((resolve) => {
          unlock = resolve;
        });
      });
    });
  }
  await saveRecording(savingSource(id, video));

  return () => {
    unlock();
    dismissSaveError(id);
    URL.revokeObjectURL(video);
    restore();
    settling = reread();
  };
}
