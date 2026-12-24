import { zonedFormat } from '../futon';
import { cutParts, position, ticksOf, type Span } from './conflict';
import classes from './ConflictTimeline.module.css';

const timeFormat = zonedFormat({ hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });

// TimelineAxis は、放送時間の図の目盛り。同じ axis を渡した TimelineLane と、横の位置がそろう (#2568、設計書 4.5)。
// 時刻は行の文字でも読めるので、図は読み上げから隠す。
export function TimelineAxis({ axis }: { axis: Span }) {
  return (
    <div className={classes.axis} aria-hidden>
      {ticksOf(axis).map((tick) => {
        const { left } = position(axis, { start: tick, end: tick });

        return (
          <span
            key={tick}
            className={classes.tick}
            data-edge={left < 5 ? 'start' : left > 95 ? 'end' : undefined}
            style={{ left: `${left}%` }}
          >
            {timeFormat.format(tick)}
          </span>
        );
      })}
    </div>
  );
}

// TimelineLane は、放送時間の図の 1 行。full は録画したい区間、planned は録画する予定の区間で、録れないなら null。
// full のうち録れない部分は斜線にする。
export function TimelineLane({
  axis,
  full,
  planned,
  color,
}: {
  axis: Span;
  full: Span;
  planned: Span | null;
  color: 'teal' | 'amber' | 'red' | 'gray';
}) {
  const bar = planned ?? full;

  return (
    <div className={classes.lane} aria-hidden>
      {cutParts(full, bar).map((cut) => (
        <Bar key={cut.start} axis={axis} span={cut} className={classes.cut} />
      ))}
      <Bar axis={axis} span={bar} className={classes.bar} color={color} />
    </div>
  );
}

function Bar({
  axis,
  span,
  className,
  color,
}: {
  axis: Span;
  span: Span;
  className: string | undefined;
  color?: string;
}) {
  const { left, width } = position(axis, span);

  return (
    <span
      className={className}
      data-color={color}
      style={{ left: `${left}%`, width: `${width}%` }}
    />
  );
}
