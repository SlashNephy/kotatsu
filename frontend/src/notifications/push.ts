// この端末の Web Push の購読 (設計書 6.2)。

// base64urlToBytes は、VAPID の公開鍵 (base64url) を、applicationServerKey に渡すバイト列にする。
export function base64urlToBytes(value: string): Uint8Array<ArrayBuffer> {
  const base64 = value
    .replaceAll('-', '+')
    .replaceAll('_', '/')
    .padEnd(Math.ceil(value.length / 4) * 4, '=');
  const binary = atob(base64);
  const bytes = new Uint8Array(new ArrayBuffer(binary.length));
  for (let i = 0; i < binary.length; i++) {
    bytes[i] = binary.charCodeAt(i);
  }

  return bytes;
}

// pushSupported は、この端末で Web Push を使えるかどうかを返す。
export function pushSupported(): boolean {
  return 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window;
}

// currentSubscription は、この端末の購読を返す。購読していなければ null。
export async function currentSubscription(): Promise<PushSubscription | null> {
  const registration = await navigator.serviceWorker.ready;

  return registration.pushManager.getSubscription();
}

function sameKey(a: ArrayBuffer | null, b: Uint8Array): boolean {
  const key = a === null ? null : new Uint8Array(a);

  return key?.length === b.length && key.every((byte, i) => byte === b[i]);
}

export type SubscriptionKeys = { endpoint: string; p256dh: string; auth: string };

// PushPermissionError は、通知を許可されなかったので購読できなかったこと。サーバーの失敗などと分けて案内する (#2563)。
// permission は、拒否された (denied) か、許可を求めるダイアログを閉じられた (default) か。
export class PushPermissionError extends Error {
  constructor(readonly permission: NotificationPermission) {
    super(`notification permission was not granted: ${permission}`);
    this.name = 'PushPermissionError';
  }
}

// subscribe は、通知の許可を求めてから、この端末で購読する。許可されなければ、PushPermissionError にする。
export async function subscribe(publicKey: string): Promise<SubscriptionKeys> {
  const permission = await Notification.requestPermission();
  if (permission !== 'granted') {
    throw new PushPermissionError(permission);
  }
  const { pushManager } = await navigator.serviceWorker.ready;
  const applicationServerKey = base64urlToBytes(publicKey);
  // サーバーのデータベースを作り直すと、VAPID の公開鍵が変わる。前の公開鍵の購読が残っていると、新しい公開鍵では購読できないので、先に解除する。
  const existing = await pushManager.getSubscription();
  if (existing !== null && !sameKey(existing.options.applicationServerKey, applicationServerKey)) {
    await existing.unsubscribe();
  }
  const subscription = await pushManager.subscribe({ userVisibleOnly: true, applicationServerKey });
  const json = subscription.toJSON();
  const p256dh = json.keys?.p256dh;
  const auth = json.keys?.auth;
  if (json.endpoint === undefined || p256dh === undefined || auth === undefined) {
    throw new Error('the push subscription has no keys');
  }

  return { endpoint: json.endpoint, p256dh, auth };
}
