// neighborServices は、同じチャンネル種別のサービスのうち、current の前と次を返す (#493)。端では反対の端へ回る。
// services は、番組表と同じ並び順のサービス。同じ種別にほかのサービスがなければ、前も次も null にする。
export function neighborServices<T extends { id: string; channelType: { type: string } }>(
  services: readonly T[],
  current: string,
): { previous: T | null; next: T | null } {
  const self = services.find((service) => service.id === current);
  if (self === undefined) {
    return { previous: null, next: null };
  }
  const sameType = services.filter((service) => service.channelType.type === self.channelType.type);
  if (sameType.length < 2) {
    return { previous: null, next: null };
  }
  const index = sameType.indexOf(self);

  return {
    previous: sameType[(index - 1 + sameType.length) % sameType.length]!,
    next: sameType[(index + 1) % sameType.length]!,
  };
}

type NumberedService = {
  id: string;
  serviceId: number;
  remoteControlKeyId?: number | null;
  channelType: { type: string };
};

// isTerrestrial は、地上波の種別かどうか。地上波はリモコンのボタンの番号 (1〜12) で、ほかはサービスの番号 (3 桁) で局を選ぶ (#2923)。
export function isTerrestrial(channelType: string): boolean {
  return channelType === 'GR';
}

// channelNumber は、数字キーで局を選ぶときの、サービスの番号。地上波は EPG のリモコンキー ID、ほかはサービス ID。分からなければ null。
export function channelNumber(service: NumberedService): number | null {
  return isTerrestrial(service.channelType.type)
    ? (service.remoteControlKeyId ?? null)
    : service.serviceId;
}

// serviceByNumber は、current と同じ種別のサービスのうち、番号が number のサービスを返す (#2923)。なければ null。
// 同じ番号のサービスが複数あれば番組表の順で先頭を選び、すでにそのどれかを見ていれば、その次 (最後なら先頭) を選ぶ。
// テレビのリモコンで、同じボタンをもう一度押すと、同じ番号の次の局へ移るのと同じ。
export function serviceByNumber<T extends NumberedService>(
  services: readonly T[],
  current: string,
  number: number,
): T | null {
  const self = services.find((service) => service.id === current);
  if (self === undefined) {
    return null;
  }
  const candidates = services.filter(
    (service) =>
      service.channelType.type === self.channelType.type && channelNumber(service) === number,
  );
  if (candidates.length === 0) {
    return null;
  }
  const index = candidates.indexOf(self);

  return candidates[(index + 1) % candidates.length]!;
}

// channelDigits は、数字キーで入力している番号 digits に、digit を足した番号を返す (#2923)。
// complete は、入力を終えて局を選ぶかどうか。終えていなければ、少し待って次の数字を受ける。
// 地上波は 1〜12 なので、1 の後だけ 2 桁目 (0〜2) を待つ。1 の後に 3〜9 を押したら、押した数字から入力し直す。
// ほかの種別は 3 桁まで受ける。
export function channelDigits(
  digits: string,
  digit: string,
  terrestrial: boolean,
): { digits: string; complete: boolean } {
  if (!terrestrial) {
    const next = `${digits}${digit}`;

    return { digits: next, complete: next.length >= 3 };
  }
  if (digits === '1' && digit <= '2') {
    return { digits: `1${digit}`, complete: true };
  }

  return { digits: digit, complete: digit !== '1' };
}
