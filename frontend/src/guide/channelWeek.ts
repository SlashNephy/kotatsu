import { fromWallClock, zoneOffset } from '../futon/timeZone';
import type { GuideColumn, GuideProgram } from './GuideGrid';
import { broadcastDay, receivedUntil } from './layout';

// channelWeekDays は、1 つのチャンネルの番組表に並べる日数。EPG が届く 8 日分にする (#482)。
export const channelWeekDays = 8;

// ChannelDay は、1 つのチャンネルの番組表の 1 カラム (1 つの放送日)。
export type ChannelDay = GuideColumn & {
  // from は、その放送日の始まり (4 時) の時刻。
  from: number;
};

// channelWeekColumns は、1 つのチャンネルの番組を、今日から days 日分の放送日ごとのカラムに分ける。
// 番組表 (GuideGrid) は、すべてのカラムが同じ時間帯 (今日の放送日) を共有するので、各カラムの番組を、今日の放送日の
// 同じ壁時計の時刻の位置へずらす。枠に書く時刻は、元の開始時刻から求める (labelAt)。ボタンの説明に入れる終了の時刻も、元の終了時刻にする (labelEndAt)。放送日をまたぐ番組は、始まった日のカラムに入れる。
// 夏時間の切り替えの日は、放送日が 23 時間か 25 時間になるので、一定の時間だけずらすと、切り替えた後の番組の位置がずれる (#2337)。
// 時計を進めて飛ばした時間帯は、カラムでは空く。時計を戻して 2 回ある時間帯の番組は、同じ位置に横に並ぶ。
export function channelWeekColumns(
  today: number,
  serviceId: string,
  label: (from: number) => string,
  programs: readonly GuideProgram[],
  days = channelWeekDays,
): ChannelDay[] {
  const start = broadcastDay(today).from;
  const startWall = start + zoneOffset(start);
  const columns: ChannelDay[] = [];
  let dayFrom = start;
  for (let i = 0; i < days; i++) {
    // 夏時間のある地域では、放送日の長さが 23 時間か 25 時間になるので、次の日の始まりは、その日の終わりから求める。
    const window = broadcastDay(dayFrom);
    // offset は、その日の始まりと今日の始まりの、壁時計での差 (1 日の倍数)。
    const offset = window.from + zoneOffset(window.from) - startWall;
    // toToday は、時刻を、今日の放送日の、壁時計で同じ時刻へ移す。今日にない時刻 (時計を進めて飛ばした時刻) は、進めた後の時刻にし、
    // 2 回ある時刻は、早いほうにする (fromWallClock)。今日のカラムは移さない。今日が時計を戻す日なら、軸に 2 回ある時間帯の
    // 番組を、それぞれの位置に置くためである。
    const toToday =
      offset === 0
        ? (time: number) => time
        : (time: number) => fromWallClock(time + zoneOffset(time) - offset);
    const moved = (program: GuideProgram) => {
      const startAt = toToday(program.startAt);
      // 終わりも壁時計の時刻で移し、飛ばした時間帯をまたぐ番組は、またいだ分だけ長く描く。
      // 終わりの時刻は番組に含まないので、その 1 ミリ秒前を移す。時計を進めた時刻にちょうど終わる番組を、飛ばした時間帯へ伸ばさないためである。
      // 2 回ある時間帯にかかる番組は、壁時計では終わりが始まりより前になりうるので、元の長さより短くしない。
      const duration = program.endAt - program.startAt;
      const end = duration > 0 ? toToday(program.endAt - 1) + 1 : startAt;
      const endAt = Math.max(end, startAt + duration);

      return { startAt, endAt };
    };
    const dayPrograms = programs
      .filter((program) => program.startAt >= window.from && program.startAt < window.to)
      .map((program) => ({
        ...program,
        ...moved(program),
        labelAt: program.startAt,
        labelEndAt: program.endAt,
      }))
      // 2 回ある時間帯の番組は、移すと元の順に並ばないので、配置 (layoutColumn) のために、開始の順に並べ直す。
      .sort((a, b) => a.startAt - b.startAt);
    // 日ごとに EPG が届いている時刻が違うので、カラムごとに、まだ届いていない時間帯を案内する。
    // 前の日から続く番組は、その日のカラムに入らないので、届いている時刻を求めるときは含める。
    const until = receivedUntil(
      programs
        .filter((program) => program.startAt < window.to)
        .map((program) => moved(program).endAt),
      toToday(window.to),
    );
    columns.push({
      id: `${serviceId}:${i}`,
      name: label(window.from),
      logoUrl: null,
      from: window.from,
      programs: dayPrograms,
      // 1 つも届いていない日は、届いている時刻が前の日になるので、日の始まりにそろえる。
      ...(until === undefined ? {} : { receivedUntil: Math.max(until, start) }),
    });
    dayFrom = window.to;
  }

  return columns;
}
