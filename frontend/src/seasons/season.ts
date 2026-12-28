// 季節に合わせた画面の飾りの、季節の決め方。今は冬 (雪) だけがある。

export type Season = 'winter';

// seasonOfMonth は、月 (1〜12) の季節を返す。飾りのない月は null を返す。冬は 12 月から 2 月。
export function seasonOfMonth(month: number): Season | null {
  return month === 12 || month === 1 || month === 2 ? 'winter' : null;
}

// seasonAt は、時刻 date の、タイムゾーン zone での季節を返す。zone を知らなければ、端末の時刻で決める。
export function seasonAt(date: Date, zone: string): Season | null {
  try {
    const month = new Intl.DateTimeFormat('en-US', { timeZone: zone, month: 'numeric' }).format(
      date,
    );

    return seasonOfMonth(Number(month));
  } catch {
    return seasonOfMonth(date.getMonth() + 1);
  }
}
