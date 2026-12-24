import { browserStorage } from '../yunomi/volume';

// lineupAlertWindowMs は、衛星の局のラインナップの変化 (チャンネルの変更、#1519) のお知らせを、画面の上に出しておく最長の長さ (設計書 付録 A)。
// 管理者がシステムの状態の画面を開くまで出し、開いたら消す。
export const lineupAlertWindowMs = 7 * 24 * 60 * 60 * 1000;

// recentLineupAlerts は、notifications のうち、now から lineupAlertWindowMs より前に起きたものを除く。
export function recentLineupAlerts<T extends { readonly occurredAt: string }>(
  notifications: readonly T[],
  now: number,
): T[] {
  return notifications.filter(
    (notification) => now - Date.parse(notification.occurredAt) <= lineupAlertWindowMs,
  );
}

// LineupAlert は、画面の上に出すお知らせ。
export type LineupAlert = {
  readonly id: string;
  readonly message: string;
  readonly occurredAt: string;
};

const rememberedKey = 'kotatsu.lineupAlert';

// rememberLineupAlert は、最後に出したお知らせを端末に保存する。null なら消す。
// 次に開いたとき、サーバーの応答を待たずに同じ場所に出し、後から入って本文を下へ動かすのを防ぐ。
export function rememberLineupAlert(storage: Storage | null, alert: LineupAlert | null) {
  if (alert === null) {
    storage?.removeItem(rememberedKey);

    return;
  }
  const { id, message, occurredAt } = alert;
  storage?.setItem(rememberedKey, JSON.stringify({ id, message, occurredAt }));
}

// loadRememberedLineupAlert は、端末に保存したお知らせを読む。読めないものと、出しておく長さを過ぎたものは null にする。
export function loadRememberedLineupAlert(
  storage: Storage | null,
  now: number,
): LineupAlert | null {
  try {
    const value: unknown = JSON.parse(storage?.getItem(rememberedKey) ?? 'null');
    if (
      typeof value !== 'object' ||
      value === null ||
      !('id' in value && 'message' in value && 'occurredAt' in value) ||
      typeof value.id !== 'string' ||
      typeof value.message !== 'string' ||
      typeof value.occurredAt !== 'string'
    ) {
      return null;
    }
    const { id, message, occurredAt } = value;

    return recentLineupAlerts([{ id, message, occurredAt }], now)[0] ?? null;
  } catch {
    return null;
  }
}

// dismissed は、システムの状態の画面で既読にした通知。読み直しを待たずに、画面の上のお知らせから外す。
const dismissed = new Set<string>();
const listeners = new Set<() => void>();
let version = 0;

// dismissLineupAlerts は、通知 ids を既読にしたことを保存し、お知らせから外す。
export function dismissLineupAlerts(ids: readonly string[]) {
  for (const id of ids) {
    dismissed.add(id);
  }
  rememberLineupAlert(browserStorage(), null);
  version += 1;
  for (const listener of listeners) {
    listener();
  }
}

// isLineupAlertDismissed は、通知 id を、システムの状態の画面で既読にしたか。
export function isLineupAlertDismissed(id: string): boolean {
  return dismissed.has(id);
}

// subscribeLineupDismissals は、既読にした通知が増えたら listener を呼ぶ。useSyncExternalStore に渡す。
export function subscribeLineupDismissals(listener: () => void): () => void {
  listeners.add(listener);

  return () => {
    listeners.delete(listener);
  };
}

// lineupDismissalsVersion は、既読にした通知が増えるたびに変わる値。useSyncExternalStore に渡す。
export function lineupDismissalsVersion(): number {
  return version;
}
