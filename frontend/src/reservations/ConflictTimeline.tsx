import { Box, Tooltip, type BoxProps } from '@mantine/core';
import { useTranslation } from 'react-i18next';

import { zonedFormat } from '../futon';
import { axisOf, cutParts, position, stackRows, ticksOf, type Span } from './conflict';
import classes from './ConflictTimeline.module.css';

const timeFormat = zonedFormat({ hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });

// TimelineEntry は、帯に置く予約 1 件。割り当ては、試算があれば試算、なければ今の割り当て。
export type TimelineEntry = {
  readonly id: string;
  readonly label: string;
  // full は、マージンを含めた、録画したい区間。
  readonly full: Span;
  // planned は、録画する予定の区間。tuner が null (競合) なら、録れない。
  readonly planned: Span;
  readonly tuner: number | null;
  readonly state: string;
  // changed は、試算で今の割り当てから変わったかどうか。
  readonly changed: boolean;
};

// TimelineTuner は、帯の行にするチューナー。number は画面に出す番号で、この画面で並べた順に 1 から振る。
// 割り当ての番号 (index) は、チューナーサーバーの構成によって負の値にもなるので、そのままは出さない。
export type TimelineTuner = {
  readonly index: number;
  readonly number: number;
  readonly types: readonly string[];
  readonly blocks: readonly Span[];
};

// ConflictTimeline は、競合している予約の一群を、チューナーごとの横の帯に置く (#2568、設計書 4.5)。
// 競合した予約は「割り当てなし」の行に置く。マージンや本編のうち削られる部分は斜線で、EDCB の予約がふさぐ時間帯は灰色で示す。
export function ConflictTimeline({
  entries,
  tuners,
  ...props
}: { entries: readonly TimelineEntry[]; tuners: readonly TimelineTuner[] } & BoxProps) {
  const { t } = useTranslation();
  const axis = axisOf(entries.map((e) => e.full));
  if (axis === null) {
    return null;
  }
  const lanes: {
    key: string;
    label: string;
    tuner: TimelineTuner | null;
    items: TimelineEntry[];
  }[] = [
    ...tuners.map((tuner) => ({
      key: `tuner-${tuner.index}`,
      label: t('reservations.conflict.tuner', {
        index: tuner.number,
        types: tuner.types.join('/'),
      }),
      tuner,
      items: entries.filter((e) => e.tuner === tuner.index),
    })),
    {
      key: 'none',
      label: t('reservations.conflict.unassigned'),
      tuner: null,
      items: entries.filter((e) => e.tuner === null),
    },
  ];

  return (
    <Box className={classes.timeline} {...props}>
      <div
        className={classes.grid}
        role="img"
        aria-label={t('reservations.conflict.timelineLabel')}
      >
        <div />
        <div className={classes.axis} aria-hidden>
          {ticksOf(axis).map((tick) => (
            <span
              key={tick}
              className={classes.tick}
              style={{ left: `${position(axis, { start: tick, end: tick }).left}%` }}
            >
              {timeFormat.format(tick)}
            </span>
          ))}
        </div>
        {lanes.map((lane) => {
          // 競合した予約は録れないので、予定ではなく録画したい区間に置く。
          const spans = lane.items.map((e) => (lane.tuner === null ? e.full : e.planned));
          // 縦にずらす位置は、削られる部分の斜線も含めた、録画したい区間で決める。予定の区間で決めると、
          // 一部のみの予約の斜線が、本編を削ったほかの予約の帯に重なる。
          const { rows, count } = stackRows(lane.items.map((e) => e.full));

          return (
            <LaneRow key={lane.key} label={lane.label} rows={count}>
              {lane.tuner?.blocks.map((block) => {
                const { left, width } = position(axis, block);
                if (width <= 0) {
                  return null;
                }

                return (
                  <Tooltip
                    key={`${block.start}-${block.end}`}
                    label={t('reservations.conflict.block')}
                  >
                    <span
                      className={classes.block}
                      style={{ left: `${left}%`, width: `${width}%` }}
                    />
                  </Tooltip>
                );
              })}
              {lane.items.map((entry, i) => {
                const top = `calc(${rows[i] ?? 0} * 2rem + 0.125rem)`;
                const bar = position(axis, spans[i] ?? entry.full);
                const cuts = lane.tuner === null ? [] : cutParts(entry.full, entry.planned);

                return (
                  <span key={entry.id}>
                    {cuts.map((cut) => {
                      const { left, width } = position(axis, cut);

                      return (
                        <span
                          key={cut.start}
                          className={classes.cut}
                          style={{ left: `${left}%`, width: `${width}%`, top }}
                        />
                      );
                    })}
                    <Tooltip
                      label={t('reservations.conflict.barTooltip', {
                        name: entry.label,
                        start: timeFormat.format(entry.planned.start),
                        end: timeFormat.format(entry.planned.end),
                        state: t(`reservations.state.${entry.state}`, {
                          defaultValue: entry.state,
                        }),
                      })}
                    >
                      <span
                        className={classes.bar}
                        data-state={entry.state}
                        data-changed={entry.changed ? '' : undefined}
                        style={{ left: `${bar.left}%`, width: `${bar.width}%`, top }}
                      >
                        {entry.label}
                      </span>
                    </Tooltip>
                  </span>
                );
              })}
            </LaneRow>
          );
        })}
      </div>
    </Box>
  );
}

function LaneRow({
  label,
  rows,
  children,
}: {
  label: string;
  rows: number;
  children: React.ReactNode;
}) {
  return (
    <>
      <div className={classes.label}>{label}</div>
      <div className={classes.lane} style={{ height: `calc(${rows} * 2rem + 0.25rem)` }}>
        {children}
      </div>
    </>
  );
}
