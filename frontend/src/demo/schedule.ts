import { GraphQLError } from 'graphql';

import {
  matchProgram,
  services,
  type DemoProgram,
  type DemoService,
  type ProgramConditionsInput,
} from './epg';

// デモの予約とルール (#857)。ルールに一致する番組からルール予約を作り、チューナーを割り当てる。
// 照合と割り当ては tenban (設計書 4.3、4.5) を簡単にしたもので、状態を変えるたびに作り直す。

// invalidGroup は、本物のサーバーと同じく、BAD_USER_INPUT のエラーコードを持つ、グループの入力のエラーを作る (#1493)。
const invalidGroup = (message: string) =>
  new GraphQLError(message, { extensions: { code: 'BAD_USER_INPUT' } });

export type SettingsInput = {
  poolId?: string | null;
  fileNameTemplate?: string | null;
  startMarginSeconds?: number | null;
  endMarginSeconds?: number | null;
  priority?: number | null;
  joinSegments?: boolean | null;
  detectCm?: boolean | null;
  generateCaptions?: boolean | null;
  transcodePreset?: string | null;
  transcodeFrameRate?: string | null;
};

// ConflictChange は、競合の試算で重ねる変更 (ReservationConflictChange)。
export type ConflictChange = {
  reservation: string;
  priority?: number | null;
  enabled?: boolean | null;
};

export type RuleInput = {
  name: string;
  memo?: string | null;
  enabled?: boolean | null;
  conditions: ProgramConditionsInput;
  settings?: SettingsInput | null;
  validFrom?: string | null;
  validUntil?: string | null;
  avoidDuplicates?: boolean | null;
  duplicateWindowDays?: number | null;
  followEventRelay?: boolean | null;
  bundleSameEpisodes?: boolean | null;
  skipEarlierEpisodes?: boolean | null;
  // groupId は、ルールを入れるグループ (#1493)。省くと、ルールを変えるときは今のグループを残す。null ならグループから外す。
  groupId?: string | null;
};

// Rule は、デモのルール。groupId は、ルールが入るグループ (null なら「その他」)。
type Rule = {
  id: string;
  input: RuleInput;
  groupId: string | null;
  createdAt: number;
  updatedAt: number;
};

// RuleGroup は、デモのルールのグループ (#1493)。並びは、Map に入れた順にする。
type RuleGroup = { id: string; name: string; createdAt: number; updatedAt: number };

type Reservation = {
  id: string;
  kind: 'PROGRAM' | 'TIME' | 'RULE';
  program: DemoProgram | null;
  service: DemoService;
  start: number;
  end: number;
  name: string;
  enabled: boolean;
  // disabledReason と disabledService は、Kotatsu が予約を無効にした理由と、先に同じエピソードを録った局 (#1500)。
  // 人が無効にした予約と、有効な予約では null。有効に戻すと消す。
  disabledReason: 'RECORDED_EPISODE' | null;
  disabledService: DemoService | null;
  followEventRelay: boolean;
  settings: SettingsInput;
  createdAt: number;
  updatedAt: number;
};

// tuners は、放送波ごとのチューナーの台数。番号は放送波をまたいで通しで振る。
const tuners: Record<string, number[]> = { GR: [0, 1], BS: [2, 3], BS4K: [4] };

export type Scheduler = ReturnType<typeof createScheduler>;

export function createScheduler(options: {
  programs: DemoProgram[];
  now: number;
  user: object;
  // changed は、予約やルールを変えたことを、画面に通知する。
  changed: (channels: string[]) => void;
}) {
  const { programs, now, user, changed } = options;
  const programsById = new Map(programs.map((item) => [item.id, item]));
  const rules = new Map<string, Rule>();
  const ruleGroups = new Map<string, RuleGroup>();
  const reservations = new Map<string, Reservation>();
  let nextId = 1;
  const newId = (type: string) => `${type}:${nextId++}`;

  // conditionsMatch は、番組がルールの条件と有効期間に当てはまるかを返す。放送中の予約とルールの結び付きにも使う。
  const conditionsMatch = (rule: Rule, item: DemoProgram) => {
    const validFrom = rule.input.validFrom == null ? -Infinity : Date.parse(rule.input.validFrom);
    const validUntil = rule.input.validUntil == null ? Infinity : Date.parse(rule.input.validUntil);

    return (
      !item.endUndecided &&
      item.start >= validFrom &&
      item.start < validUntil &&
      matchProgram(item, rule.input.conditions)
    );
  };
  // ruleMatches は、新しくルール予約を作る番組かを返す。放送が始まった番組は含めない。
  const ruleMatches = (rule: Rule, item: DemoProgram) =>
    item.start > now && conditionsMatch(rule, item);

  const reservationOf = (programId: string) =>
    [...reservations.values()].find((item) => item.program?.id === programId);

  const matchingRules = (reservation: Reservation) =>
    reservation.program === null
      ? []
      : [...rules.values()].filter(
          (rule) => rule.input.enabled !== false && conditionsMatch(rule, reservation.program!),
        );

  // syncRules は、有効なルールに一致する番組のうち、予約のないものにルール予約を作り、
  // どのルールにも一致しなくなったルール予約を消す。無効にしたルール予約は、無効にしたルールも含めて、
  // 一致するルールがある限り残す。ルールを有効に戻したときに、消した予約が戻らないようにするため。
  const syncRules = () => {
    for (const reservation of reservations.values()) {
      if (reservation.kind !== 'RULE') {
        continue;
      }
      const kept = reservation.enabled
        ? matchingRules(reservation).length > 0
        : [...rules.values()].some((rule) => conditionsMatch(rule, reservation.program!));
      if (!kept) {
        reservations.delete(reservation.id);
      }
    }
    for (const rule of rules.values()) {
      if (rule.input.enabled === false) {
        continue;
      }
      for (const item of programs) {
        if (ruleMatches(rule, item) && reservationOf(item.id) === undefined) {
          const id = newId('Reservation');
          reservations.set(id, {
            id,
            kind: 'RULE',
            program: item,
            service: item.service,
            start: item.start,
            end: item.end,
            name: item.name,
            enabled: true,
            disabledReason: null,
            disabledService: null,
            followEventRelay: rule.input.followEventRelay !== false,
            settings: {},
            createdAt: now,
            updatedAt: now,
          });
        }
      }
    }
  };

  // assignments は、有効な予約に、優先度の高い順、同じなら開始の早い順にチューナーを割り当てる。空いているチューナーがなければ競合にする。
  // changes は、競合の試算 (#2568) で重ねる変更。無効にした予約は割り当てない。
  const assignments = (changes: ReadonlyMap<string, ConflictChange> = new Map()) => {
    const result = new Map<string, { state: string; tuner: number | null }>();
    // 優先度の順に置くので、開始の順とは限らない。チューナーごとに、置いた予約の区間を持ち、重ならないチューナーを選ぶ。
    const placed = new Map<number, { start: number; end: number }[]>();
    const active = [...reservations.values()]
      .filter((item) => item.enabled && item.end > now && changes.get(item.id)?.enabled !== false)
      .toSorted((a, b) => priorityOf(b, changes) - priorityOf(a, changes) || a.start - b.start);
    for (const reservation of active) {
      const candidates = tuners[reservation.service.channelType.type] ?? [];
      const tuner = candidates.find(
        (index) =>
          !(placed.get(index) ?? []).some(
            (slot) => slot.start < reservation.end && reservation.start < slot.end,
          ),
      );
      if (tuner === undefined) {
        result.set(reservation.id, { state: 'CONFLICT', tuner: null });
        continue;
      }
      placed.set(tuner, [
        ...(placed.get(tuner) ?? []),
        { start: reservation.start, end: reservation.end },
      ]);
      result.set(reservation.id, { state: 'OK', tuner });
    }

    return result;
  };

  // priorityOf は、試算に使う予約の優先度。変更がなければ、予約自体の上書き (デモには全体の既定値とルールの上書きはない)。
  const priorityOf = (reservation: Reservation, changes: ReadonlyMap<string, ConflictChange>) =>
    changes.get(reservation.id)?.priority ?? reservation.settings.priority ?? 0;

  // conflict は、予約 id と競合している予約の一群と、changes を重ねた試算を返す (#2568)。デモの割り当てに合わせ、一群は、
  // 同じ放送波で時間の重なる予約を、開いた予約からたどって集める。デモはマージンを削らず、EDCB の予約もない。
  const conflict = (id: string, input: readonly ConflictChange[]) => {
    const target = reservations.get(id);
    if (target === undefined || !target.enabled || target.end <= now) {
      return null;
    }
    const changes = new Map(input.map((change) => [change.reservation, change]));
    const current = assignments();
    const trial = assignments(changes);
    const type = target.service.channelType.type;
    const active = [...reservations.values()].filter(
      (item) => item.enabled && item.end > now && item.service.channelType.type === type,
    );
    const group = [target];
    for (let i = 0; i < group.length; i++) {
      const member = group[i]!;
      for (const item of active) {
        if (!group.includes(item) && item.start < member.end && member.start < item.end) {
          group.push(item);
        }
      }
    }
    const conflicted = group.some((item) => current.get(item.id)?.state !== 'OK');
    const view = (assignment: { state: string; tuner: number | null }, item: Reservation) => ({
      state: assignment.state,
      tuner: assignment.tuner,
      plannedStartAt: new Date(item.start).toISOString(),
      plannedEndAt: new Date(item.end).toISOString(),
    });
    const entries = conflicted
      ? group
          .toSorted((a, b) => a.start - b.start || a.id.localeCompare(b.id))
          .map((item) => {
            const assigned = current.get(item.id) ?? { state: 'PENDING', tuner: null };
            const next = trial.get(item.id);

            return {
              reservation: reservationView(item, current),
              priority: priorityOf(item, changes),
              enabled: next !== undefined,
              recording: false,
              fullStartAt: new Date(item.start).toISOString(),
              fullEndAt: new Date(item.end).toISOString(),
              current: view(assigned, item),
              trial: next === undefined ? null : view(next, item),
            };
          })
      : [];

    return {
      entries,
      worsened: [],
      tuners: conflicted
        ? (tuners[type] ?? []).map((index) => ({ index, types: [type], blocks: [], overtimes: [] }))
        : [],
    };
  };

  const settingsView = (settings: SettingsInput | null | undefined) => ({
    poolId: settings?.poolId ?? null,
    fileNameTemplate: settings?.fileNameTemplate ?? null,
    startMarginSeconds: settings?.startMarginSeconds ?? null,
    endMarginSeconds: settings?.endMarginSeconds ?? null,
    priority: settings?.priority ?? null,
    joinSegments: settings?.joinSegments ?? null,
    detectCm: settings?.detectCm ?? null,
    generateCaptions: settings?.generateCaptions ?? null,
    transcodePreset: settings?.transcodePreset ?? null,
    transcodeFrameRate: settings?.transcodeFrameRate ?? null,
  });

  const conditionsView = (conditions: ProgramConditionsInput) => ({
    keywords: (conditions.keywords ?? []).map((keyword) => ({
      text: keyword.text,
      regexp: keyword.regexp ?? false,
      caseSensitive: keyword.caseSensitive ?? false,
      fields: keyword.fields,
    })),
    keywordMatch: conditions.keywordMatch ?? 'ALL',
    excludeKeywords: (conditions.excludeKeywords ?? []).map((keyword) => ({
      text: keyword.text,
      regexp: keyword.regexp ?? false,
      caseSensitive: keyword.caseSensitive ?? false,
      fields: keyword.fields,
    })),
    channelTypes: conditions.channelTypes ?? [],
    services: services.filter((item) => (conditions.services ?? []).includes(item.id)),
    excludeServices: services.filter((item) =>
      (conditions.excludeServices ?? []).includes(item.id),
    ),
    genres: (conditions.genres ?? []).map((genre) => ({ lv1: genre.lv1, lv2: genre.lv2 ?? null })),
    excludeGenres: (conditions.excludeGenres ?? []).map((genre) => ({
      lv1: genre.lv1,
      lv2: genre.lv2 ?? null,
    })),
    timeRanges: conditions.timeRanges ?? [],
    minDurationSeconds: conditions.minDurationSeconds ?? null,
    maxDurationSeconds: conditions.maxDurationSeconds ?? null,
    freeOnly: conditions.freeOnly ?? false,
    marks: [],
    excludeMarks: [],
  });

  const ruleGroupView = (group: RuleGroup) => ({
    __typename: 'RuleGroup',
    id: group.id,
    name: group.name,
    position: [...ruleGroups.keys()].indexOf(group.id),
    createdAt: new Date(group.createdAt).toISOString(),
    updatedAt: new Date(group.updatedAt).toISOString(),
  });
  // groupNameOf は、グループの名前の前後の空白を除き、本物のサーバーと同じく、空の名前と同じ名前を拒む。
  const groupNameOf = (name: string, except?: string) => {
    const trimmed = name.trim();
    if (trimmed === '' || trimmed.length > 100) {
      throw invalidGroup('invalid rule group: name must be 1 to 100 characters');
    }
    if ([...ruleGroups.values()].some((group) => group.id !== except && group.name === trimmed)) {
      throw invalidGroup('invalid rule group: the name is already used by another group');
    }

    return trimmed;
  };
  const groupOrThrow = (id: string) => {
    const group = ruleGroups.get(id);
    if (group === undefined) {
      throw new GraphQLError('rule group not found', { extensions: { code: 'NOT_FOUND' } });
    }

    return group;
  };

  const ruleView = (rule: Rule) => ({
    __typename: 'Rule',
    id: rule.id,
    name: rule.input.name,
    memo: rule.input.memo ?? '',
    enabled: rule.input.enabled !== false,
    conditions: conditionsView(rule.input.conditions),
    settings: settingsView(rule.input.settings),
    validFrom: rule.input.validFrom ?? null,
    validUntil: rule.input.validUntil ?? null,
    avoidDuplicates: rule.input.avoidDuplicates ?? false,
    duplicateWindowDays: rule.input.duplicateWindowDays ?? null,
    followEventRelay: rule.input.followEventRelay !== false,
    bundleSameEpisodes: rule.input.bundleSameEpisodes ?? false,
    skipEarlierEpisodes: rule.input.skipEarlierEpisodes ?? false,
    group: rule.groupId === null ? null : ruleGroupView(groupOrThrow(rule.groupId)),
    createdAt: new Date(rule.createdAt).toISOString(),
    createdBy: user,
    updatedAt: new Date(rule.updatedAt).toISOString(),
    updatedBy: user,
    // デモには録画履歴のもとになるルールの録画がないので、止まったかどうかは判断できない。
    activity: null,
    upcomingReservationCount: [...reservations.values()].filter(
      (item) =>
        item.kind === 'RULE' &&
        item.end > now &&
        item.program !== null &&
        conditionsMatch(rule, item.program),
    ).length,
  });

  const reservationView = (reservation: Reservation, assigned = assignments()) => {
    const assignment = reservation.enabled
      ? (assigned.get(reservation.id) ?? { state: 'PENDING', tuner: null })
      : { state: 'PENDING', tuner: null };
    const startMargin = reservation.settings.startMarginSeconds ?? 0;
    const endMargin = reservation.settings.endMarginSeconds ?? 0;
    const planned = assignment.tuner !== null;

    return {
      __typename: 'Reservation',
      id: reservation.id,
      kind: reservation.kind,
      service: reservation.service,
      eventId: reservation.program?.eventId ?? null,
      startAt: new Date(reservation.start).toISOString(),
      endAt: new Date(reservation.end).toISOString(),
      name: reservation.name,
      description: reservation.program?.description ?? '',
      genres: reservation.program?.genres ?? [],
      enabled: reservation.enabled,
      disabledReason: reservation.disabledReason,
      disabledService: reservation.disabledService,
      followEventRelay: reservation.followEventRelay,
      settings: settingsView(reservation.settings),
      assignment: {
        state: assignment.state,
        tuner: assignment.tuner,
        plannedStartAt: planned
          ? new Date(reservation.start - startMargin * 1000).toISOString()
          : null,
        plannedEndAt: planned ? new Date(reservation.end + endMargin * 1000).toISOString() : null,
        // デモの割り当ては、チューナーを取り合っている相手 (#1502) までは求めない。
        peers: [],
      },
      rules: matchingRules(reservation).map(ruleView),
      createdAt: new Date(reservation.createdAt).toISOString(),
      createdBy: user,
      updatedAt: new Date(reservation.updatedAt).toISOString(),
      updatedBy: user,
    };
  };

  // setEnabled は、予約を有効にするか無効にする。有効に戻すときは、本物のサーバーと同じく、Kotatsu が無効にした理由を消す (#1500)。
  const setEnabled = (reservation: Reservation, enabled: boolean) => {
    reservation.enabled = enabled;
    if (enabled) {
      reservation.disabledReason = null;
      reservation.disabledService = null;
    }
  };

  const createRule = (input: RuleInput) => {
    const id = newId('Rule');
    const groupId = input.groupId ?? null;
    if (groupId !== null) {
      groupOrThrow(groupId);
    }
    const rule = { id, input, groupId, createdAt: now, updatedAt: now };
    rules.set(id, rule);
    syncRules();

    return rule;
  };

  const createProgramReservation = (
    programId: string,
    followEventRelay: boolean,
    settings: SettingsInput,
  ) => {
    const item = programsById.get(programId);
    if (item === undefined) {
      throw new Error('the program is not found');
    }
    const existing = reservationOf(programId);
    // ルール予約と無効にした予約は、本物のサーバー (PromoteReservation) と同じく、有効な手動の番組予約にする (#1432)。
    // 有効な番組予約は、そのまま返す。
    if (existing !== undefined && (existing.kind === 'RULE' || !existing.enabled)) {
      existing.kind = 'PROGRAM';
      setEnabled(existing, true);
      existing.followEventRelay = followEventRelay;
      existing.settings = settings;
      existing.updatedAt = now;
    }
    if (existing !== undefined) {
      return existing;
    }
    const id = newId('Reservation');
    const reservation: Reservation = {
      id,
      kind: 'PROGRAM',
      program: item,
      service: item.service,
      start: item.start,
      end: item.end,
      name: item.name,
      enabled: true,
      disabledReason: null,
      disabledService: null,
      followEventRelay,
      settings,
      createdAt: now,
      updatedAt: now,
    };
    reservations.set(id, reservation);

    return reservation;
  };

  // 最初の状態。ルールを 2 つと、番組予約を 1 つ置く。
  createRule({
    name: 'こたつ探偵',
    memo: '深夜のアニメを毎話録る',
    conditions: { keywords: [{ text: 'こたつ探偵', fields: ['NAME'] }] },
    avoidDuplicates: true,
    duplicateWindowDays: 7,
  });
  createRule({
    name: '縁側の午後',
    conditions: {
      keywords: [{ text: '縁側の午後', fields: ['NAME'] }],
      channelTypes: ['GR'],
    },
  });
  // 地上波の「こたつ探偵」の 2 つ目の予約は、BS で先に録ったものと同じエピソードと分かって、録り始めにやめたものとして見せる (#1500)。
  // 一覧の先頭の行は、ほかの画面の検証で無効にして使うので、避ける。
  const recordedOn = services.find((service) => service.serviceId === 181) ?? null;
  const stopped = [...reservations.values()]
    .filter((item) => item.name.includes('こたつ探偵') && item.service.channelType.type === 'GR')
    .toSorted((a, b) => a.start - b.start)[1];
  if (stopped !== undefined) {
    stopped.enabled = false;
    stopped.disabledReason = 'RECORDED_EPISODE';
    stopped.disabledService = recordedOn;
  }
  const firstMovie = programs.find((item) => item.start > now && item.name.startsWith('映画'));
  if (firstMovie !== undefined) {
    createProgramReservation(firstMovie.id, true, {});
  }

  const reservationChanged = () => changed(['RESERVATIONS', 'ASSIGNMENTS']);
  const ruleChanged = () => changed(['RULES', 'RESERVATIONS', 'ASSIGNMENTS']);

  const ruleOrThrow = (id: string) => {
    const rule = rules.get(id);
    if (rule === undefined) {
      throw new Error('the rule is not found');
    }

    return rule;
  };
  const reservationOrThrow = (id: string) => {
    const reservation = reservations.get(id);
    if (reservation === undefined) {
      throw new Error('the reservation is not found');
    }

    return reservation;
  };

  // deleteOne は、予約を消す。ルール予約は、消すと次の照合でまた作られるので、消さずに無効にする。
  // ルールにも一致する手動の番組予約は、同じ理由で、無効にしたルール予約に戻す。
  const deleteOne = (reservation: Reservation) => {
    if (reservation.kind === 'PROGRAM' && matchingRules(reservation).length > 0) {
      reservation.kind = 'RULE';
      reservation.settings = {};
    }
    if (reservation.kind === 'RULE') {
      reservation.enabled = false;
      reservation.updatedAt = now;

      return reservation;
    }
    reservations.delete(reservation.id);

    return null;
  };

  return {
    // 番組と node から引くもの
    reservationOfProgram: (programId: string) => {
      const reservation = reservationOf(programId);

      return reservation === undefined ? null : reservationView(reservation);
    },
    node: (id: string) => {
      const reservation = reservations.get(id);
      if (reservation !== undefined) {
        return reservationView(reservation);
      }
      const rule = rules.get(id);
      if (rule !== undefined) {
        return ruleView(rule);
      }
      const group = ruleGroups.get(id);

      return group === undefined ? undefined : ruleGroupView(group);
    },

    // conditionsView は、条件の入力を、tenban が返す ProgramConditions の形にする。視聴ルールでも使う。
    conditionsView,

    // Query
    rules: () => [...rules.values()].map(ruleView),
    ruleGroups: () => [...ruleGroups.values()].map(ruleGroupView),
    reservations: (args: {
      from: string;
      to: string;
      states?: string[] | null;
      kinds?: string[] | null;
      enabled?: boolean | null;
      rule?: string | null;
    }) => {
      const from = Date.parse(args.from);
      const to = Date.parse(args.to);
      const assigned = assignments();
      const rule = args.rule == null ? undefined : rules.get(args.rule);
      return (
        [...reservations.values()]
          .filter((item) => item.start < to && item.end > from)
          .filter((item) => args.enabled == null || item.enabled === args.enabled)
          .filter(
            (item) =>
              args.rule == null ||
              (rule !== undefined && item.program !== null && conditionsMatch(rule, item.program)),
          )
          .toSorted((a, b) => a.start - b.start)
          .map((item) => reservationView(item, assigned))
          .filter((item) => args.states == null || args.states.includes(item.assignment.state))
          // kinds を渡すと、その種類の予約だけを返す (#2558)。
          .filter(
            (item) =>
              args.kinds == null || args.kinds.length === 0 || args.kinds.includes(item.kind),
          )
      );
    },
    previewRule: (args: { input: RuleInput }) =>
      programs
        .filter((item) =>
          ruleMatches(
            { id: '', input: args.input, groupId: null, createdAt: now, updatedAt: now },
            item,
          ),
        )
        .toSorted((a, b) => a.start - b.start),

    // Mutation
    createProgramReservation: (input: {
      program: string;
      followEventRelay?: boolean | null;
      settings?: SettingsInput | null;
    }) => {
      const reservation = createProgramReservation(
        input.program,
        input.followEventRelay !== false,
        input.settings ?? {},
      );
      reservationChanged();

      return reservationView(reservation);
    },
    createTimeReservation: (input: {
      service: string;
      startAt: string;
      endAt: string;
      name?: string | null;
      settings?: SettingsInput | null;
    }) => {
      const service = services.find((item) => item.id === input.service);
      if (service === undefined) {
        throw new Error('the service is not found');
      }
      const id = newId('Reservation');
      const reservation: Reservation = {
        id,
        kind: 'TIME',
        program: null,
        service,
        start: Date.parse(input.startAt),
        end: Date.parse(input.endAt),
        name: input.name ?? '',
        enabled: true,
        disabledReason: null,
        disabledService: null,
        followEventRelay: false,
        settings: input.settings ?? {},
        createdAt: now,
        updatedAt: now,
      };
      reservations.set(id, reservation);
      reservationChanged();

      return reservationView(reservation);
    },
    updateReservation: (
      id: string,
      input: {
        enabled?: boolean | null;
        followEventRelay?: boolean | null;
        settings?: SettingsInput | null;
        startAt?: string | null;
        endAt?: string | null;
        name?: string | null;
      },
    ) => {
      const reservation = reservationOrThrow(id);
      if (input.enabled != null) {
        setEnabled(reservation, input.enabled);
      }
      if (input.followEventRelay != null) {
        reservation.followEventRelay = input.followEventRelay;
      }
      if (input.settings !== undefined) {
        reservation.settings = input.settings ?? {};
      }
      // 時刻と名前は、時刻予約でだけ変えられる。
      if (reservation.kind === 'TIME') {
        reservation.start = input.startAt == null ? reservation.start : Date.parse(input.startAt);
        reservation.end = input.endAt == null ? reservation.end : Date.parse(input.endAt);
        reservation.name = input.name ?? reservation.name;
      }
      reservation.updatedAt = now;
      reservationChanged();

      return reservationView(reservation);
    },
    deleteReservation: (id: string) => {
      const kept = deleteOne(reservationOrThrow(id));
      reservationChanged();

      return { id, reservation: kept === null ? null : reservationView(kept) };
    },
    deleteReservations: (ids: string[]) => {
      let processed = 0;
      for (const id of ids) {
        const reservation = reservations.get(id);
        if (reservation !== undefined) {
          deleteOne(reservation);
          processed += 1;
        }
      }
      reservationChanged();

      return { processed, skipped: ids.length - processed };
    },
    setReservationsEnabled: (ids: string[], enabled: boolean) => {
      let processed = 0;
      for (const id of ids) {
        const reservation = reservations.get(id);
        if (reservation !== undefined) {
          setEnabled(reservation, enabled);
          reservation.updatedAt = now;
          processed += 1;
        }
      }
      reservationChanged();

      return { processed, skipped: ids.length - processed };
    },
    createRule: (input: RuleInput) => {
      const rule = createRule(input);
      ruleChanged();

      return ruleView(rule);
    },
    updateRule: (id: string, input: RuleInput) => {
      const rule = ruleOrThrow(id);
      // groupId を省いたら、今のグループを残す (#1493)。
      if (input.groupId !== undefined) {
        if (input.groupId !== null) {
          groupOrThrow(input.groupId);
        }
        rule.groupId = input.groupId;
      }
      rule.input = input;
      rule.updatedAt = now;
      syncRules();
      ruleChanged();

      return ruleView(rule);
    },
    deleteRule: (id: string) => {
      ruleOrThrow(id);
      rules.delete(id);
      syncRules();
      ruleChanged();

      return id;
    },
    deleteRules: (ids: string[]) => {
      const processed = ids.filter((id) => rules.delete(id)).length;
      syncRules();
      ruleChanged();

      return { processed, skipped: ids.length - processed };
    },
    setRulesEnabled: (ids: string[], enabled: boolean) => {
      let processed = 0;
      for (const id of ids) {
        const rule = rules.get(id);
        if (rule !== undefined) {
          rule.input = { ...rule.input, enabled };
          rule.updatedAt = now;
          processed += 1;
        }
      }
      syncRules();
      ruleChanged();

      return { processed, skipped: ids.length - processed };
    },
    // ルールのグループ (#1493)。グループは照合に関わらないので、予約は作り直さない。
    createRuleGroup: (name: string) => {
      const group = {
        id: newId('RuleGroup'),
        name: groupNameOf(name),
        createdAt: now,
        updatedAt: now,
      };
      ruleGroups.set(group.id, group);
      changed(['RULES']);

      return ruleGroupView(group);
    },
    renameRuleGroup: (id: string, name: string) => {
      const group = groupOrThrow(id);
      group.name = groupNameOf(name, id);
      group.updatedAt = now;
      changed(['RULES']);

      return ruleGroupView(group);
    },
    reorderRuleGroups: (ids: string[]) => {
      if (ids.length !== ruleGroups.size || new Set(ids).size !== ids.length) {
        throw invalidGroup('invalid rule group: ids must contain every group exactly once');
      }
      const ordered = ids.map(groupOrThrow);
      ruleGroups.clear();
      for (const group of ordered) {
        ruleGroups.set(group.id, group);
      }
      changed(['RULES']);

      return ordered.map(ruleGroupView);
    },
    deleteRuleGroup: (id: string) => {
      groupOrThrow(id);
      ruleGroups.delete(id);
      // 中のルールは消さず、「その他」に戻す。
      for (const rule of rules.values()) {
        if (rule.groupId === id) {
          rule.groupId = null;
        }
      }
      changed(['RULES']);

      return id;
    },
    // setRulesGroup は、ルールをまとめてグループに移す。ルールの変えた日は変えない。
    setRulesGroup: (ids: string[], groupId: string | null) => {
      if (groupId !== null) {
        groupOrThrow(groupId);
      }
      let processed = 0;
      for (const id of ids) {
        const rule = rules.get(id);
        if (rule !== undefined) {
          rule.groupId = groupId;
          processed += 1;
        }
      }
      changed(['RULES']);

      return { processed, skipped: ids.length - processed };
    },
    ruleView: (id: string) => ruleView(ruleOrThrow(id)),
    conflict,
    // findRule は、ルールを返す。消していれば null。
    findRule: (id: string) => {
      const rule = rules.get(id);

      return rule === undefined ? null : ruleView(rule);
    },
    // recordingRules は、録画の最初の状態を作るための、今あるルールと、その条件の照合。
    recordingRules: () =>
      [...rules.values()].map((rule) => ({
        id: rule.id,
        name: rule.input.name,
        matches: (item: DemoProgram) => conditionsMatch(rule, item),
      })),
  };
}
