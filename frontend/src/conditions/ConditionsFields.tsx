import {
  ActionIcon,
  Button,
  Card,
  Checkbox,
  Chip,
  Code,
  Group,
  MultiSelect,
  NumberInput,
  SegmentedControl,
  Stack,
  Switch,
  Text,
  TextInput,
  Tooltip,
} from '@mantine/core';
import {
  Minus,
  MonitorX,
  Plus,
  RadioTower,
  Search,
  SearchX,
  Shapes,
  Tv,
  X,
  CalendarClock,
  Type,
} from 'lucide-react';
import { CardTitle, InfoPopover } from '../futon';
import { useEffect, useRef, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

import { DraftNumberInput } from '../futon/DraftNumberInput';
import { markDescription, markOptions } from '../futon/programMarks';
import { GenreMultiSelect } from '../guide/GenreMultiSelect';
import { decodeGenre, encodeGenre } from '../guide/guideView';
import {
  durationsReversed,
  emptyKeyword,
  keywordFields,
  type ConditionsForm,
  type KeywordErrors,
  type KeywordField,
  type KeywordMatch,
  type KeywordRow,
  type TimeRangeRow,
} from './form';
import { renderServiceOption, serviceGroups } from '../guide/serviceOption';

const weekdays = [0, 1, 2, 3, 4, 5, 6];

const fieldKeys = {
  NAME: 'rules.field.NAME',
  DESCRIPTION: 'rules.field.DESCRIPTION',
  EXTENDED: 'rules.field.EXTENDED',
} as const;
const weekdayKeys = [
  'rules.weekday.0',
  'rules.weekday.1',
  'rules.weekday.2',
  'rules.weekday.3',
  'rules.weekday.4',
  'rules.weekday.5',
  'rules.weekday.6',
] as const;

// toTime と fromTime は、0 時からの分と、HH:MM を行き来させる。
const toTime = (minute: number) =>
  `${String(Math.floor(minute / 60)).padStart(2, '0')}:${String(minute % 60).padStart(2, '0')}`;
const fromTime = (time: string) => {
  const [hour = '0', minute = '0'] = time.split(':');

  return Number(hour) * 60 + Number(minute);
};

export type ServiceOption = {
  id: string;
  name: string;
  logoUrl: string | null | undefined;
  serviceId: number;
  channelType: { displayName: string };
  // gone は、上流 (チューナーサーバー) から消えたサービスかどうか (#1973)。すでに選んでいるものだけを、マークを付けて選択肢に残す。
  gone?: boolean;
};

type Props = {
  value: ConditionsForm;
  onChange: (patch: Partial<ConditionsForm>) => void;
  // keywordErrors は、キーワードの行ごとの誤り (#2545)。番組の検索が、tenban の返した誤りを渡す。
  keywordErrors?: KeywordErrors;
  // hasServices が false の種別 (上流から消えていないサービスを持たない種別) は、選んでいるときだけ選択肢に残す (#1973)。
  channelTypes: readonly {
    type: string;
    displayName: string;
    hasServices?: boolean;
    enabled?: boolean;
  }[];
  services: readonly ServiceOption[];
};

// ConditionsFields は、番組の条件の入力欄 (設計書 3.5)。キーワード、放送局、ジャンル、スケジュールのカードを並べる。
// 番組の検索とルールの編集で、同じものを使う。
export function ConditionsFields({
  value,
  onChange,
  channelTypes,
  services,
  keywordErrors,
}: Props) {
  const { t } = useTranslation();

  return (
    <>
      <Card withBorder>
        <Stack gap="sm">
          <CardTitle icon={Type}>{t('rules.section.keywords')}</CardTitle>
          <KeywordRows
            label={t('rules.keywords')}
            description={
              value.keywordMatch === 'ANY'
                ? t('rules.keywordsAnyDescription')
                : t('rules.keywordsDescription')
            }
            match={value.keywordMatch}
            onMatchChange={(keywordMatch) => onChange({ keywordMatch })}
            icon={<Search size={16} aria-hidden />}
            rows={value.keywords}
            onChange={(keywords) => onChange({ keywords })}
            errors={keywordErrors?.keywords}
          />
          <KeywordRows
            label={t('rules.excludeKeywords')}
            description={t('rules.excludeKeywordsDescription')}
            icon={<SearchX size={16} aria-hidden />}
            rows={value.excludeKeywords}
            onChange={(excludeKeywords) => onChange({ excludeKeywords })}
            errors={keywordErrors?.excludeKeywords}
          />
          <MarkChips
            marks={value.marks}
            excludeMarks={value.excludeMarks}
            onChange={(marks, excludeMarks) => onChange({ marks, excludeMarks })}
          />
        </Stack>
      </Card>
      <Card withBorder>
        <Stack gap="sm">
          <CardTitle icon={Tv}>{t('rules.section.broadcast')}</CardTitle>
          <MultiSelect
            label={t('rules.channelTypes')}
            leftSection={<RadioTower size={16} aria-hidden />}
            // サービスのない種別と、管理者が無効にした種別は、選んでいるときだけ出す。
            data={channelTypes
              .filter(
                (type) =>
                  (type.hasServices !== false && type.enabled !== false) ||
                  value.channelTypes.includes(type.type),
              )
              .map((type) => ({ value: type.type, label: type.displayName }))}
            value={value.channelTypes}
            onChange={(selected) => onChange({ channelTypes: selected })}
            clearable
          />
          <ServiceMultiSelect
            label={t('rules.services')}
            icon={<Tv size={16} aria-hidden />}
            services={services}
            value={value.services}
            onChange={(selected) => onChange({ services: selected })}
          />
          <ServiceMultiSelect
            label={t('rules.excludeServices')}
            description={t('rules.excludeServicesDescription')}
            icon={<MonitorX size={16} aria-hidden />}
            services={services}
            value={value.excludeServices}
            onChange={(selected) => onChange({ excludeServices: selected })}
          />
          <Switch
            label={t('search.freeOnly')}
            checked={value.freeOnly}
            onChange={(e) => onChange({ freeOnly: e.currentTarget.checked })}
          />
        </Stack>
      </Card>
      <Card withBorder>
        <Stack gap="sm">
          <CardTitle icon={Shapes}>{t('rules.section.genres')}</CardTitle>
          <GenreMultiSelect
            label={t('rules.genres')}
            leftSection={<Shapes size={16} aria-hidden />}
            keep={[...value.genres, ...value.excludeGenres]}
            value={value.genres.map(encodeGenre)}
            onChange={(selected) => onChange({ genres: selected.map(decodeGenre) })}
          />
          <GenreMultiSelect
            label={t('rules.excludeGenres')}
            leftSection={<Shapes size={16} aria-hidden />}
            keep={[...value.genres, ...value.excludeGenres]}
            value={value.excludeGenres.map(encodeGenre)}
            onChange={(selected) => onChange({ excludeGenres: selected.map(decodeGenre) })}
          />
        </Stack>
      </Card>
      <Card withBorder>
        <Stack gap="sm">
          <CardTitle icon={CalendarClock}>{t('rules.section.schedule')}</CardTitle>
          <TimeRangeRows
            rows={value.timeRanges}
            onChange={(timeRanges) => onChange({ timeRanges })}
          />
          <Group grow align="flex-start">
            <NumberInput
              label={t('rules.minDuration')}
              value={
                value.minDurationSeconds == null ? '' : Math.round(value.minDurationSeconds / 60)
              }
              onChange={(minutes) =>
                onChange({ minDurationSeconds: typeof minutes === 'number' ? minutes * 60 : null })
              }
              min={1}
              allowDecimal={false}
              suffix={t('guide.view.minutes')}
            />
            <NumberInput
              label={t('rules.maxDuration')}
              error={durationsReversed(value) ? t('rules.durationOrder') : undefined}
              value={
                value.maxDurationSeconds == null ? '' : Math.round(value.maxDurationSeconds / 60)
              }
              onChange={(minutes) =>
                onChange({ maxDurationSeconds: typeof minutes === 'number' ? minutes * 60 : null })
              }
              min={1}
              allowDecimal={false}
              suffix={t('guide.view.minutes')}
            />
          </Group>
        </Stack>
      </Card>
    </>
  );
}

type KeywordRowsProps = {
  label: string;
  // description は、欄の説明。見出しの横の info のアイコンを押すと出す。
  description: string;
  // match と onMatchChange は、キーワードの照合のしかた。渡したときだけ、見出しの横に切り替えを出す。
  match?: KeywordMatch;
  onMatchChange?: (match: KeywordMatch) => void;
  icon: ReactNode;
  rows: KeywordRow[];
  onChange: (rows: KeywordRow[]) => void;
  // fields は、選べる項目。録画は詳細では探さないので、録画の検索では番組名と概要だけにする (#966)。
  // 空にすると、項目を選ぶ欄を出さない。字幕の文で探すキーワードに使う (#2215)。
  fields?: readonly KeywordField[];
  // newRow は、行を足したときの初めの値。
  newRow?: () => KeywordRow;
  // errors は、行ごとの誤りの理由 (#2545)。行と同じ並びで、誤りのない行は undefined。誤りは、その行の語の欄の下に出す。
  errors?: readonly (string | undefined)[];
};

// MarkChips は、番組名の囲み文字 (新、字など) を選ぶ欄。テーブルの囲み文字をすべてチップで並べ、
// 押すたびに、含める、除外する、選ばない、の順に切り替える。
// 一覧にない囲み文字 (API で保存したもの) も、選んだまま残すために並べる。
function MarkChips({
  marks,
  excludeMarks,
  onChange,
}: {
  marks: string[];
  excludeMarks: string[];
  onChange: (marks: string[], excludeMarks: string[]) => void;
}) {
  const { t } = useTranslation();
  const known = markOptions.flatMap((option) => option.labels);
  const others = [...new Set([...marks, ...excludeMarks])].filter((mark) => !known.includes(mark));
  const groups = [
    ...markOptions.map((option) => ({
      key: option.group,
      label: t(`rules.markGroup.${option.group}`),
      items: option.labels,
    })),
    ...(others.length > 0
      ? [{ key: 'others', label: t('rules.markGroup.others'), items: others }]
      : []),
  ];
  // 押した順でなく、テーブルの順にそろえて持つ。
  const order = [...known, ...others];
  const sorted = (list: string[]) => [...list].sort((a, b) => order.indexOf(a) - order.indexOf(b));
  const cycle = (mark: string) => {
    if (marks.includes(mark)) {
      onChange(
        marks.filter((m) => m !== mark),
        sorted([...excludeMarks, mark]),
      );
    } else if (excludeMarks.includes(mark)) {
      onChange(
        marks,
        excludeMarks.filter((m) => m !== mark),
      );
    } else {
      onChange(sorted([...marks, mark]), excludeMarks);
    }
  };

  return (
    <Stack gap={6} role="group" aria-label={t('rules.marks')}>
      <div>
        <Text size="sm" fw={700}>
          {t('rules.marks')}
        </Text>
        <Text size="xs" c="dimmed">
          {t('rules.marksDescription')}
        </Text>
      </div>
      {groups.map((group) => (
        <Stack key={group.key} gap={4}>
          <Text size="xs" c="dimmed">
            {group.label}
          </Text>
          <Group gap={4}>
            {group.items.map((mark) => {
              const excluded = excludeMarks.includes(mark);
              const description = markDescription(mark);
              const name =
                description === undefined
                  ? mark
                  : t('rules.markWithDescription', { mark, description });

              return (
                // Chip の根は見えない input を包むので、ツールチップは外側の要素に付ける。
                <Tooltip
                  key={mark}
                  label={description}
                  disabled={description === undefined}
                  withArrow
                >
                  <span>
                    <Chip
                      size="xs"
                      checked={excluded || marks.includes(mark)}
                      onChange={() => cycle(mark)}
                      color={excluded ? 'gray' : undefined}
                      icon={
                        excluded ? (
                          <Minus size={12} strokeWidth={3} aria-hidden />
                        ) : (
                          <Plus size={12} strokeWidth={3} aria-hidden />
                        )
                      }
                      aria-label={
                        excluded
                          ? t('rules.markState.exclude', { mark: name })
                          : marks.includes(mark)
                            ? t('rules.markState.include', { mark: name })
                            : name
                      }
                    >
                      {mark}
                    </Chip>
                  </span>
                </Tooltip>
              );
            })}
          </Group>
        </Stack>
      ))}
    </Stack>
  );
}

// ServiceMultiSelect は、サービスを選ぶ欄。同じ名前のサービスが別の種別にもあるので、種別とサービス ID を添える。
export function ServiceMultiSelect({
  label,
  description,
  icon,
  services,
  value,
  onChange,
}: {
  label: string;
  description?: string;
  icon: ReactNode;
  services: readonly ServiceOption[];
  value: string[];
  onChange: (selected: string[]) => void;
}) {
  const { t } = useTranslation();
  // 上流から消えたサービスは、この欄で選んでいるときだけ出す。選択肢から外すと、保存のときに黙って外れたように見える (#1973)。
  const options = services.filter((service) => service.gone !== true || value.includes(service.id));

  return (
    <MultiSelect
      label={label}
      description={description}
      leftSection={icon}
      data={serviceGroups(options, (service) => {
        const name = `${service.name}（${service.channelType.displayName}・${service.serviceId}）`;

        return service.gone === true ? t('rules.goneService', { name }) : name;
      })}
      renderOption={renderServiceOption(options)}
      value={value}
      onChange={onChange}
      searchable
      clearable
    />
  );
}

// KeywordRows は、キーワードの行を足し、変え、消す。番組の検索とルールの編集のほか、録画の検索でも使う (#966)。
export function KeywordRows({
  label,
  description,
  match,
  onMatchChange,
  icon,
  rows,
  onChange,
  fields = keywordFields,
  newRow = emptyKeyword,
  errors = [],
}: KeywordRowsProps) {
  const { t } = useTranslation();
  const change = (index: number, patch: Partial<KeywordRow>) =>
    onChange(rows.map((row, i) => (i === index ? { ...row, ...patch } : row)));
  // 行を消したら、その位置に来た行 (末尾なら前の行) の語の欄へフォーカスを移す。行が残らなければ追加のボタンへ移す (#2548)。
  // 消したボタンは描き直しで無くなり、移さないとフォーカスが body に落ちる。
  // 行を足したら、続けて語を打てるよう、足した行の語の欄へ移す。
  const container = useRef<HTMLDivElement | null>(null);
  const addButton = useRef<HTMLButtonElement | null>(null);
  const removedAt = useRef<number | null>(null);
  const added = useRef(false);
  useEffect(() => {
    const inputs = container.current?.querySelectorAll<HTMLInputElement>('[data-keyword-text]');
    if (added.current) {
      added.current = false;
      inputs?.[inputs.length - 1]?.focus();

      return;
    }
    const index = removedAt.current;
    if (index === null) {
      return;
    }
    removedAt.current = null;
    const next = inputs?.[Math.min(index, inputs.length - 1)];
    (next ?? addButton.current)?.focus();
  }, [rows]);

  return (
    <Stack gap="sm" ref={container}>
      <div>
        <Group justify="space-between" gap="xs" wrap="wrap">
          <Group gap={4} wrap="nowrap">
            <Text size="sm" fw={700}>
              {label}
            </Text>
            <InfoPopover name={label}>{description}</InfoPopover>
          </Group>
          {match !== undefined && onMatchChange !== undefined && (
            <SegmentedControl
              size="xs"
              // 録画の検索では番組名と字幕の文で 2 つ並ぶので、欄の見出しで区別する (#2215)。
              aria-label={t('rules.keywordMatch.label', { label })}
              value={match}
              onChange={(next) => onMatchChange(next === 'ANY' ? 'ANY' : 'ALL')}
              data={[
                { value: 'ALL', label: t('rules.keywordMatch.ALL') },
                { value: 'ANY', label: t('rules.keywordMatch.ANY') },
              ]}
            />
          )}
        </Group>
      </div>
      {rows.map((row, index) => (
        // 狭い幅にも収まるよう、1 行目に語と消すボタン、2 行目に照合のしかたを並べる。
        <Stack key={index} gap="xs">
          {/* 誤りを欄の下に出すと行が高くなるので、消すボタンは上に寄せ、欄の高さ (36px) の中央に置く (#2545)。 */}
          <Group gap="xs" wrap="nowrap" align="flex-start">
            <TextInput
              // 行が複数あっても見分けられるよう、何行目かを名前に含める (#2545)。
              aria-label={t('rules.keywordRow', { label, index: index + 1 })}
              // 誤りは、欄の下に出し、Mantine が欄を不正とし、説明として結び付ける (#2545)。
              error={
                errors[index] === undefined ? undefined : (
                  <>
                    {t('rules.keywordRowError')}{' '}
                    <Code style={{ overflowWrap: 'anywhere' }}>{errors[index]}</Code>
                  </>
                )
              }
              data-keyword-text
              leftSection={icon}
              value={row.text}
              onChange={(e) => change(index, { text: e.currentTarget.value })}
              style={{ flex: 1 }}
              // 等幅にするのは語の欄だけにし、欄の下の誤りの文には当てない。
              styles={{ input: { fontFamily: row.regexp ? 'monospace' : undefined } }}
            />
            <ActionIcon
              variant="subtle"
              color="gray"
              mt={4}
              aria-label={t('rules.removeKeywordRow', { label, index: index + 1 })}
              onClick={() => {
                removedAt.current = index;
                onChange(rows.filter((_, i) => i !== index));
              }}
            >
              <X size={16} aria-hidden />
            </ActionIcon>
          </Group>
          {/* 字幕の文のように、照合する項目のないキーワードでは項目を選ぶ欄を出さない (#2215)。 */}
          {fields.length > 0 && (
            <Group gap="sm" wrap="wrap" pl="sm">
              <Chip.Group
                multiple
                value={row.fields}
                onChange={(fields) => change(index, { fields: fields as KeywordField[] })}
              >
                <Group gap={4}>
                  {fields.map((field) => (
                    <Chip key={field} value={field} size="xs">
                      {t(fieldKeys[field])}
                    </Chip>
                  ))}
                </Group>
              </Chip.Group>
            </Group>
          )}
          <Group gap="sm" wrap="wrap" pl="sm">
            <Checkbox
              size="xs"
              label={t('rules.regexp')}
              checked={row.regexp}
              onChange={(e) => change(index, { regexp: e.currentTarget.checked })}
            />
            <Checkbox
              size="xs"
              label={t('rules.caseSensitive')}
              checked={row.caseSensitive}
              onChange={(e) => change(index, { caseSensitive: e.currentTarget.checked })}
            />
          </Group>
        </Stack>
      ))}
      <Group>
        <Button
          ref={addButton}
          type="button"
          variant="default"
          size="xs"
          leftSection={<Plus size={14} aria-hidden />}
          onClick={() => {
            added.current = true;
            onChange([...rows, newRow()]);
          }}
        >
          {t('rules.addKeyword')}
        </Button>
      </Group>
    </Stack>
  );
}

type TimeRangeRowsProps = {
  rows: TimeRangeRow[];
  onChange: (rows: TimeRangeRow[]) => void;
};

// TimeRangeRows は、曜日と時間帯の行を足し、変え、消す。
function TimeRangeRows({ rows, onChange }: TimeRangeRowsProps) {
  const { t } = useTranslation();
  const change = (index: number, patch: Partial<TimeRangeRow>) =>
    onChange(rows.map((row, i) => (i === index ? { ...row, ...patch } : row)));

  return (
    <Stack gap={6}>
      <Group gap={4} wrap="nowrap">
        <Text size="sm" fw={700}>
          {t('rules.timeRanges')}
        </Text>
        <InfoPopover name={t('rules.timeRanges')}>{t('rules.timeRangesDescription')}</InfoPopover>
      </Group>
      {rows.map((row, index) => (
        <Group key={index} gap="xs" wrap="wrap">
          <Chip.Group
            multiple
            value={row.weekdays.map(String)}
            onChange={(values) =>
              change(index, { weekdays: values.map(Number).sort((a, b) => a - b) })
            }
          >
            <Group gap={4}>
              {weekdays.map((weekday) => (
                <Chip key={weekday} value={String(weekday)} size="xs">
                  {t(weekdayKeys[weekday]!)}
                </Chip>
              ))}
            </Group>
          </Chip.Group>
          <TextInput
            type="time"
            aria-label={t('rules.startTime')}
            value={toTime(row.startMinute)}
            onChange={(e) => {
              // 時か分を消している途中は空の値が届くので、始まりの時刻を変えずに、入力し終えるのを待つ。
              if (e.currentTarget.value !== '') {
                change(index, { startMinute: fromTime(e.currentTarget.value) });
              }
            }}
            w={110}
            size="xs"
          />
          {t('rules.rangeFrom')}
          <DraftNumberInput
            aria-label={t('rules.rangeDuration')}
            value={row.durationMinutes}
            onChange={(value) => change(index, { durationMinutes: value ?? 60 })}
            min={1}
            max={7 * 24 * 60}
            allowDecimal={false}
            suffix={t('guide.view.minutes')}
            w={110}
            size="xs"
          />
          <ActionIcon
            variant="subtle"
            color="gray"
            aria-label={t('rules.removeRow')}
            onClick={() => onChange(rows.filter((_, i) => i !== index))}
          >
            <X size={16} aria-hidden />
          </ActionIcon>
        </Group>
      ))}
      <Group>
        <Button
          type="button"
          variant="default"
          size="xs"
          leftSection={<Plus size={14} aria-hidden />}
          onClick={() =>
            onChange([...rows, { weekdays: [], startMinute: 20 * 60, durationMinutes: 60 }])
          }
        >
          {t('rules.addTimeRange')}
        </Button>
      </Group>
    </Stack>
  );
}
