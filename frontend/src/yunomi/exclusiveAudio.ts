import { useEffect, useInsertionEffect, useRef, useSyncExternalStore } from 'react';

import type { PlayerMedia } from './playerMedia';
import { browserStorage } from './volume';

// 同じブラウザで複数のタブやウィンドウにプレイヤーを開いているとき、最後に再生を始めたかミュートを外したプレイヤーの音だけを鳴らし、
// ほかのプレイヤーを消音する (#2924)。TVTest のプラグイン MuteInact と同じ振る舞い。同じオリジンのタブどうしで BroadcastChannel を使う。

// storageKey は、ほかのタブを消音するかを保存するキー。同じ端末のタブの話なので、ほかの端末とは同期しない。
const storageKey = 'kotatsu.player.muteOtherTabs';
// changeEvent は、同じタブの中で変えたことを通知するイベント。storage イベントは、ほかのタブにしか届かない。
const changeEvent = 'kotatsu:mute-other-tabs';
// channelName は、音を出すプレイヤーを通知し合う BroadcastChannel の名前。
const channelName = 'kotatsu.player.audio';

// AudioClaim は、音を出すことにしたプレイヤーが送るメッセージ。id は、送ったプレイヤーを見分ける値、at は、音を出すことにした時刻 (ミリ秒)。
type AudioClaim = { type: 'claim'; id: string; at: number };

// isNewer は、claim が、このプレイヤーが最後に音を出すことにした時刻 (own) より後かどうかを返す。
// 2 つのタブでほぼ同時に再生を始めると、互いの通知が後から届くので、古い通知では消音しない。時刻が同じなら、id で決める。
export function isNewer(claim: AudioClaim, own: { at: number; id: string } | null): boolean {
  if (own === null) {
    return true;
  }

  return claim.at > own.at || (claim.at === own.at && claim.id > own.id);
}

// loadMuteOtherTabs は、ほかのタブを消音するかを読む。既定では消音する。読めなければ、既定の true を返す。
export function loadMuteOtherTabs(storage: Pick<Storage, 'getItem'> | null): boolean {
  try {
    return storage?.getItem(storageKey) !== 'false';
  } catch {
    return true;
  }
}

function subscribeSetting(onChange: () => void): () => void {
  window.addEventListener('storage', onChange);
  window.addEventListener(changeEvent, onChange);

  return () => {
    window.removeEventListener('storage', onChange);
    window.removeEventListener(changeEvent, onChange);
  };
}

function getSettingSnapshot(): boolean {
  return loadMuteOtherTabs(browserStorage());
}

// useMuteOtherTabs は、ほかのタブを消音するかと、それを変える関数を返す。ほかのタブで変えても追う。
export function useMuteOtherTabs(): [boolean, (enabled: boolean) => void] {
  const enabled = useSyncExternalStore(subscribeSetting, getSettingSnapshot);

  return [
    enabled,
    (next) => {
      try {
        browserStorage()?.setItem(storageKey, String(next));
      } catch {
        // 書けなければ、次に開いたときは既定に戻るだけ。
      }
      window.dispatchEvent(new Event(changeEvent));
    },
  ];
}

// playerId は、通知を送ったプレイヤーを見分ける値を作る。crypto.randomUUID は安全なコンテキスト (HTTPS か localhost) にしかないので、
// LAN の中の HTTP で開いても動くよう、どこでも使える crypto.getRandomValues で作る。
export function playerId(): string {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte) =>
    byte.toString(16).padStart(2, '0'),
  ).join('');
}

// useExclusiveAudio は、media のプレイヤーを、ほかのタブのプレイヤーと音を譲り合わせる。
// media が再生を始めたときと、ミュートを外したときに、ほかのタブへ音を出すことを通知する。
// ほかのタブが音を出すことにしたら、鳴っていれば setMutedQuietly(true) で消音し、onMuted を呼ぶ。
// 消音したことは、この端末のミュートとして保存しない (新しく開いたタブまで消音で始まらないよう)。
// 自動で消音した後に、このプレイヤーで再生を始め直したら、ミュートを外して音を出す。
// enabled でない間 (設定で切ったとき) は、通知も受けもしない。
export function useExclusiveAudio({
  media,
  enabled,
  setMutedQuietly,
  onMuted,
}: {
  media: PlayerMedia | null;
  enabled: boolean;
  setMutedQuietly: (muted: boolean) => void;
  onMuted: () => void;
}): void {
  const latest = useRef({ setMutedQuietly, onMuted });
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    latest.current = { setMutedQuietly, onMuted };
  });

  useEffect(() => {
    if (media === null || !enabled || typeof BroadcastChannel === 'undefined') {
      return;
    }
    const id = playerId();
    const channel = new BroadcastChannel(channelName);
    // autoMuted は、ほかのタブのために、このプレイヤーを消音したかどうか。
    let autoMuted = false;
    let wasMuted = media.muted;
    // claimed は、このプレイヤーが最後に音を出すことにした時刻。
    let claimed: { at: number; id: string } | null = null;
    const claim = () => {
      autoMuted = false;
      claimed = { at: Date.now(), id };
      channel.postMessage({ type: 'claim', ...claimed } satisfies AudioClaim);
    };
    const onPlay = () => {
      if (autoMuted) {
        latest.current.setMutedQuietly(false);
      }
      if (!media.muted) {
        claim();
      }
    };
    const onVolumeChange = () => {
      if (!media.muted) {
        // ミュートを外したら、自動で消音したことは忘れる。止めている間に外した後、自分で消音したのを、再生で外さないためである。
        autoMuted = false;
        // 鳴らしている間にミュートを外したら (自動で外したときも)、このプレイヤーが音を出す。
        if (wasMuted && !media.paused) {
          claim();
        }
      }
      wasMuted = media.muted;
    };
    channel.onmessage = (event: MessageEvent<AudioClaim>) => {
      // 止めているか、消音しているプレイヤーは、音を出していないので、そのままにする。
      if (
        event.data?.type !== 'claim' ||
        event.data.id === id ||
        media.paused ||
        media.muted ||
        !isNewer(event.data, claimed)
      ) {
        return;
      }
      autoMuted = true;
      latest.current.setMutedQuietly(true);
      latest.current.onMuted();
    };
    media.addEventListener('play', onPlay);
    media.addEventListener('volumechange', onVolumeChange);
    // 開いたときにすでに鳴っていれば、このプレイヤーが音を出す。
    if (!media.paused && !media.muted) {
      claim();
    }

    return () => {
      media.removeEventListener('play', onPlay);
      media.removeEventListener('volumechange', onVolumeChange);
      channel.close();
    };
  }, [media, enabled]);
}
