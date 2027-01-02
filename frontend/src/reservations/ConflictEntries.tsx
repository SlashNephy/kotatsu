import { Alert, Anchor, Button, Card, Menu, Stack, Text } from '@mantine/core';
import { Link } from '@tanstack/react-router';
import {
  CalendarClock,
  CalendarX,
  CircleCheck,
  CircleSlash,
  Clock,
  TriangleAlert,
  type LucideIcon,
} from 'lucide-react';
import { useId, useRef, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

import {
  CardTitle,
  MoreMenu,
  ProgramTitle,
  splitProgramMarks,
  toHalfWidth,
  zonedFormat,
} from '../futon';
import { broadcastDay, dateOf } from '../guide/layout';
import { RecordingStateBadge } from '../recordings/RecordingStateBadge';
import { AlternativeBroadcasts } from './AlternativeBroadcasts';
import { axisOf, overlapPeak, position, type Span } from './conflict';
import classes from './ConflictEntries.module.css';
import { TimelineAxis, TimelineLane } from './ConflictTimeline';

const dateTimeFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});
const timeFormat = zonedFormat({ hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });

// ConflictEntry は、競合している一群の予約 1 件。
export type ConflictEntry = {
  readonly id: string;
  // programId は、予約の番組。時刻予約と、番組表から消えた番組では null。
  readonly programId: string | null;
  readonly name: string;
  readonly service: string;
  readonly channelType: string;
  // broadcast は放送の時刻、full はマージンを含めた録画したい区間。
  readonly broadcast: Span;
  readonly full: Span;
  // trial は、試算の割り当て。無効にした予約では null。
  readonly trial: {
    readonly state: string;
    readonly tuner: number | null;
    readonly planned: Span;
  } | null;
  readonly recording: boolean;
  // preferred は、優先度が一群のほかの予約より高く、これ以上は優先できないかどうか。
  readonly preferred: boolean;
};

// ConflictOvertime は、番組が延長し、予定の終わりを過ぎても続いている録画。span は、延長した分としてチューナーを使う見込みの時間帯。
export type ConflictOvertime = {
  readonly id: string;
  readonly name: string;
  readonly service: string;
  readonly span: Span;
};

// ConflictTuner は、一群の予約を受信できるチューナー。blocks は、EDCB の予約が使う時間帯。
export type ConflictTuner = {
  readonly index: number;
  readonly types: readonly string[];
  readonly blocks: readonly Span[];
  readonly overtimes: readonly ConflictOvertime[];
};

// ConflictEntries は、競合している一群の予約を、試算の結果ごとのカードに分けて並べ、優先する予約と無効にする予約を選ばせる
// (#2568、設計書 4.5)。カードが分かれても重なりを見比べられるよう、放送時間の図は同じ時間軸にそろえる。
// readOnly なら操作のボタンを出さない。locked なら、ボタンを出したまま押せなくする。
// 全体を録れない見込みの番組の下には、代わりに録れる別の放送を並べる (#3275)。
export function ConflictEntries({
  entries,
  tuners,
  readOnly,
  locked,
  onPrefer,
  onEnabled,
}: {
  entries: readonly ConflictEntry[];
  tuners: readonly ConflictTuner[];
  readOnly: boolean;
  locked: boolean;
  onPrefer: (id: string) => void;
  onEnabled: (id: string, enabled: boolean) => void;
}) {
  const { t } = useTranslation();
  // moving は、操作した予約と、操作の前の割り当て。試算で行が別のカードに移るか、押したボタンがなくなると、フォーカスが
  // 失われるので、番組名に移す。試算を待つ間は、操作の前の行のままなので移さない。
  const moving = useRef<{ id: string; from: string } | null>(null);
  const axis = axisOf(entries.map((entry) => entry.full));
  if (axis === null) {
    return null;
  }
  const blocks = tuners.flatMap((tuner, i) =>
    tuner.blocks
      .filter((block) => position(axis, block).width > 0)
      .map((block) => ({ block, number: i + 1, types: tuner.types.join('/') })),
  );
  // 延長した録画は、優先度を変えてもチューナーを譲らないので、操作のボタンを出さず、一群の予約と分けて示す (#3305)。
  const overtimes = tuners.flatMap((tuner) =>
    tuner.overtimes.filter((overtime) => position(axis, overtime.span).width > 0),
  );

  return (
    <>
      {groups.map(({ group, icon }) => {
        const members = entries.filter((entry) => groupOf(entry) === group);
        if (members.length === 0) {
          return null;
        }

        return (
          <Section
            key={group}
            icon={icon}
            title={t(`reservations.conflict.group.${group}`)}
            axis={axis}
          >
            {members.map((entry) => (
              <EntryRow
                key={entry.id}
                axis={axis}
                entry={entry}
                readOnly={readOnly}
                locked={locked}
                takeFocus={() => {
                  const focus =
                    moving.current?.id === entry.id && moving.current.from !== placeOf(entry);
                  if (focus) {
                    moving.current = null;
                  }

                  return focus;
                }}
                onPrefer={() => {
                  moving.current = { id: entry.id, from: placeOf(entry) };
                  onPrefer(entry.id);
                }}
                onEnabled={(enabled) => {
                  moving.current = { id: entry.id, from: placeOf(entry) };
                  onEnabled(entry.id, enabled);
                }}
              />
            ))}
          </Section>
        );
      })}
      {overtimes.length > 0 && (
        <Section icon={Clock} title={t('reservations.conflict.overtime')} axis={axis}>
          {overtimes.map(({ id, name, service, span }) => (
            <li key={id} className={classes.row}>
              <Stack gap={0}>
                <Text size="sm">
                  {name === '' ? t('reservations.untitled') : <ProgramTitle name={name} />}
                </Text>
                <Text size="xs" c="dimmed">
                  {toHalfWidth(service)}
                </Text>
                <Text size="xs" c="dimmed">
                  {t('reservations.conflict.overtimeUntil', { end: timeFormat.format(span.end) })}
                </Text>
              </Stack>
              <div>
                <TimelineLane axis={axis} full={span} planned={span} color="gray" />
              </div>
            </li>
          ))}
        </Section>
      )}
      {blocks.length > 0 && (
        <Section icon={CalendarClock} title={t('reservations.conflict.block')} axis={axis}>
          {blocks.map(({ block, number, types }) => (
            <li key={`${number}-${block.start}`} className={classes.row}>
              <Stack gap={0}>
                <Text size="sm">{t('reservations.conflict.tuner', { index: number, types })}</Text>
                <Text size="xs" c="dimmed">
                  {t('range', {
                    from: dateTimeFormat.format(block.start),
                    to: timeFormat.format(block.end),
                  })}
                </Text>
              </Stack>
              <div>
                <TimelineLane axis={axis} full={block} planned={block} color="gray" />
              </div>
            </li>
          ))}
        </Section>
      )}
    </>
  );
}

function Section({
  icon,
  title,
  axis,
  children,
}: {
  icon: LucideIcon;
  title: string;
  axis: Span;
  children: ReactNode;
}) {
  return (
    <Card withBorder padding="sm" component="section" aria-label={title}>
      <Stack gap="xs">
        <div className={classes.row}>
          <CardTitle icon={icon}>{title}</CardTitle>
          <div>
            <TimelineAxis axis={axis} />
          </div>
        </div>
        <ul className={classes.list}>{children}</ul>
      </Stack>
    </Card>
  );
}

function EntryRow({
  axis,
  entry,
  readOnly,
  locked,
  takeFocus,
  onPrefer,
  onEnabled,
}: {
  axis: Span;
  entry: ConflictEntry;
  readOnly: boolean;
  locked: boolean;
  takeFocus: () => boolean;
  onPrefer: () => void;
  onEnabled: (enabled: boolean) => void;
}) {
  const { t } = useTranslation();
  const nameId = useId();
  const group = groupOf(entry);
  const problem = group === 'conflict' || group === 'partial';
  // preferable は、優先度を上げれば録れるかもしれない予約かどうか。
  const preferable = problem && !entry.preferred && !readOnly;

  return (
    <li className={classes.row}>
      <Stack gap={0}>
        <Anchor
          id={nameId}
          size="sm"
          ref={(element: HTMLAnchorElement | null) => {
            if (element !== null && takeFocus()) {
              element.focus();
            }
          }}
          renderRoot={(props) => (
            <Link
              {...props}
              to="/guide"
              search={{
                date: dateOf(broadcastDay(entry.broadcast.start).from),
                type: entry.channelType,
                reservation: entry.id,
              }}
            />
          )}
        >
          {entry.name === '' ? t('reservations.untitled') : <ProgramTitle name={entry.name} />}
        </Anchor>
        <Text size="xs" c="dimmed">
          {toHalfWidth(entry.service)}
        </Text>
        <Text size="xs" c="dimmed">
          {t('range', {
            from: dateTimeFormat.format(entry.broadcast.start),
            to: timeFormat.format(entry.broadcast.end),
          })}
        </Text>
        {group === 'partial' && entry.trial !== null && (
          <Text size="xs">
            {t('reservations.planned', {
              start: timeFormat.format(entry.trial.planned.start),
              end: timeFormat.format(entry.trial.planned.end),
            })}
          </Text>
        )}
      </Stack>
      <div>
        <TimelineLane
          axis={axis}
          full={entry.full}
          planned={group === 'ok' || group === 'partial' ? (entry.trial?.planned ?? null) : null}
          color={colors[group]}
        />
      </div>
      <div className={classes.actions}>
        {entry.recording && <RecordingStateBadge state="RECORDING" />}
        {preferable && (
          <Button size="xs" aria-describedby={nameId} disabled={locked} onClick={onPrefer}>
            {t('reservations.conflict.prefer')}
          </Button>
        )}
        {!readOnly &&
          !entry.recording &&
          (preferable ? (
            <MoreMenu name={nameOf(t('reservations.untitled'), entry.name)} disabled={locked}>
              <Menu.Item
                leftSection={<CircleSlash size={14} aria-hidden />}
                onClick={() => onEnabled(false)}
              >
                {t('reservations.disable')}
              </Menu.Item>
            </MoreMenu>
          ) : (
            <Button
              size="xs"
              variant="default"
              aria-describedby={nameId}
              disabled={locked}
              onClick={() => onEnabled(group === 'disabled')}
            >
              {group === 'disabled' ? t('reservations.enable') : t('reservations.disable')}
            </Button>
          ))}
      </div>
      {problem && entry.programId !== null && (
        <div className={classes.alternatives}>
          <AlternativeBroadcasts programId={entry.programId} canEdit={!readOnly} />
        </div>
      )}
    </li>
  );
}

// maxListed は、先頭の警告に番組名を並べる件数の上限。
const maxListed = 3;

// ConflictSummary は、録画できないか一部しか録れない見込みの予約と、その理由を先頭にまとめる。
// 試算で競合が解けたときは、そのことを示す。
export function ConflictSummary({
  entries,
  tuners,
}: {
  entries: readonly ConflictEntry[];
  tuners: readonly ConflictTuner[];
}) {
  const { t } = useTranslation();
  const problems = entries.filter((e) => groupOf(e) === 'conflict' || groupOf(e) === 'partial');
  if (problems.length === 0) {
    return (
      <Alert color="teal" variant="light" icon={<CircleCheck size={16} aria-hidden />}>
        <Text size="sm">{t('reservations.conflict.trialResolved')}</Text>
      </Alert>
    );
  }
  // 件数が多いときに警告が画面を埋めないよう、番組名の代わりに件数を出し、理由は最も多く重なる時間帯だけにする。
  const listed = problems.length <= maxListed;
  const shortages = problems
    .map((entry) => shortageOf(entry, entries, tuners))
    .filter((shortage) => shortage !== null)
    .sort((a, b) => b.programs - a.programs);
  const reasons = new Set(
    (listed ? shortages : shortages.slice(0, 1)).map((shortage) =>
      t('reservations.conflict.shortage', {
        range: t('range', {
          from: dateTimeFormat.format(shortage.span.start),
          to: timeFormat.format(shortage.span.end),
        }),
        programs: shortage.programs,
        tuners: shortage.tuners,
      }),
    ),
  );
  const lines = listed
    ? problems.map((entry) =>
        t(
          `reservations.conflict.problem.${groupOf(entry) === 'conflict' ? 'conflict' : 'partial'}`,
          {
            name: nameOf(t('reservations.untitled'), entry.name),
            service: toHalfWidth(entry.service),
          },
        ),
      )
    : (['conflict', 'partial'] as const).flatMap((group) => {
        const count = problems.filter((entry) => groupOf(entry) === group).length;

        return count > 0 ? [t(`reservations.conflict.problemCount.${group}`, { count })] : [];
      });

  return (
    <Alert
      color={problems.some((e) => groupOf(e) === 'conflict') ? 'red' : 'amber'}
      variant="light"
      icon={<TriangleAlert size={16} aria-hidden />}
    >
      <Stack gap={4}>
        {lines.map((line, i) => (
          <Text key={i} size="sm" fw={700}>
            {line}
          </Text>
        ))}
        {[...reasons].map((reason) => (
          <Text key={reason} size="sm">
            {reason}
          </Text>
        ))}
      </Stack>
    </Alert>
  );
}

// groups は、カードを並べる順。録れない予約を先に出す。
const groups = [
  { group: 'conflict', icon: CalendarX },
  { group: 'partial', icon: TriangleAlert },
  { group: 'ok', icon: CircleCheck },
  { group: 'disabled', icon: CircleSlash },
] as const satisfies readonly { group: string; icon: LucideIcon }[];

const colors = { conflict: 'red', partial: 'amber', ok: 'teal', disabled: 'gray' } as const;

// groupOf は、試算の結果から、予約を置くカードを決める。
function groupOf(entry: ConflictEntry): keyof typeof colors {
  if (entry.trial === null) {
    return 'disabled';
  }

  return entry.trial.state === 'CONFLICT'
    ? 'conflict'
    : entry.trial.state === 'PARTIAL'
      ? 'partial'
      : 'ok';
}

// placeOf は、行を置くカードと、行のボタンの組が変わったかを見分ける値。
function placeOf(entry: ConflictEntry): string {
  return `${groupOf(entry)}:${entry.preferred}`;
}

// shortageOf は、entry の放送中に最も多く重なる時間帯と、そこで重なる番組の数、使えるチューナーの数を返す。
// 重なる番組がチューナーより多くないとき (マージンや EDCB の予約が原因のとき) は、数では理由を説明できないので null を返す。
function shortageOf(
  entry: ConflictEntry,
  entries: readonly ConflictEntry[],
  tuners: readonly ConflictTuner[],
): { span: Span; programs: number; tuners: number } | null {
  const usable = new Set(
    tuners.filter((tuner) => tuner.types.includes(entry.channelType)).map((tuner) => tuner.index),
  );
  // 別の種別でも、同じチューナーに割り当てた番組は数える。割り当てのない番組は、種別が同じものだけを数える。
  const rivals = entries.filter(
    ({ trial, channelType }) =>
      trial !== null &&
      (trial.tuner === null ? channelType === entry.channelType : usable.has(trial.tuner)),
  );
  const { span, members } = overlapPeak(
    entry.broadcast,
    rivals.map((rival) => rival.broadcast),
  );

  return members.length > usable.size
    ? { span, programs: members.length, tuners: usable.size }
    : null;
}

// nameOf は、一覧と同じく、番組名を半角にそろえ、囲み文字を外す。名前がなければ untitled を返す。
export function nameOf(untitled: string, name: string): string {
  return name === '' ? untitled : toHalfWidth(splitProgramMarks(name).name);
}
