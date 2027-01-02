import {
  Box,
  Alert,
  Button,
  Card,
  Fieldset,
  Grid,
  Group,
  Modal,
  Select,
  NumberInput,
  Stack,
  Switch,
  Text,
  Textarea,
  TextInput,
  Menu,
} from '@mantine/core';
import { Trash2, SlidersHorizontal, Video } from 'lucide-react';
import { DraftNumberInput } from '../futon/DraftNumberInput';
import { useTimeZoneLabel } from '../futon/timeZone';
import { useBlocker, useLocation, useNavigate } from '@tanstack/react-router';
import { useRef, useState, type ComponentProps, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';

import classes from './RuleEditor.module.css';
import type { RuleEditorCreateMutation } from './__generated__/RuleEditorCreateMutation.graphql';
import type { RuleEditorDeleteMutation } from './__generated__/RuleEditorDeleteMutation.graphql';
import type { RuleEditorUpdateMutation } from './__generated__/RuleEditorUpdateMutation.graphql';
import { durationsReversed, hasRuleTargets, keywordErrorsOf } from '../conditions/form';
import { Authorship, CardTitle, MoreMenu } from '../futon';
import { ConditionsFields, type ServiceOption } from '../conditions/ConditionsFields';
import { cmDetectorOf, toInput, toSaveInput, type RuleForm } from './form';
import { RuleGroupSelect } from './RuleGroupSelect';
import { inputKey, RulePreview, type RejectedInput } from './RulePreview';
import { RuleRelaxations } from './RuleRelaxations';
import { useSyncedForm } from './useSyncedForm';
import { InheritedFileNameTemplateField } from '../reservations/FileNameTemplateField';
import { MarginFields } from '../reservations/MarginFields';
import { PoolSelect } from '../reservations/PoolSelect';
import {
  frameRateOptions,
  optionOfPreset,
  presetOfOption,
  transcodeOptions,
  useTranscodePresets,
} from './transcode';
import { fromValidFromDate, fromValidUntilDate, validFromDate, validUntilDate } from './validity';

// joinDefault は、分かれたファイルをつなぐかどうかと CM を見分けるかどうかの選択で、全体の既定値に従うことを表す値。
const joinDefault = 'default';

type Props = {
  // ruleId は、編集するルールの ID。新しいルールなら undefined。
  ruleId: string | undefined;
  // deleted は、開いた後にルールが消えたかどうか。入力した内容を残し、新しいルールとして保存させる (#3298)。ruleId は undefined にする。
  deleted?: boolean;
  initial: RuleForm;
  channelTypes: readonly {
    type: string;
    displayName: string;
    hasServices?: boolean;
    enabled?: boolean;
  }[];
  services: readonly ServiceOption[];
  // pools は、選べる保存先プールの ID。defaultPoolId は、全体の既定値の保存先プール (null なら自動で選ぶ)。
  pools: readonly string[];
  defaultPoolId: string | null;
  // groups は、ルールを入れられるグループ (#1493)。一覧で並べる順に渡す。
  groups: readonly { readonly id: string; readonly name: string }[];
  // readOnly は、視聴者ロールのユーザーのように、ルールを変えられないかどうか。
  readOnly: boolean;
  // stalled は、止まったルール (設計書 4.3) のときだけ渡す。条件をゆるめる候補を出すのに使う。
  stalled?: { missedCount: number; ruleKeyword: string };
  // authorship は、ルールを誰がいつ作り、変えたか。新しいルールなら undefined。
  authorship?: ComponentProps<typeof Authorship>;
};

// ruleEditorRuleFragment は、編集の画面が読むルールの項目。保存の結果でも同じ項目を受け取り、ストアに古い値を残さない (#533)。
export const ruleEditorRuleFragment = graphql`
  fragment RuleEditor_rule on Rule {
    id
    createdAt
    createdBy {
      displayName
    }
    updatedAt
    updatedBy {
      displayName
    }
    name
    memo
    enabled
    conditions {
      keywords {
        text
        regexp
        caseSensitive
        fields
      }
      keywordMatch
      excludeKeywords {
        text
        regexp
        caseSensitive
        fields
      }
      channelTypes
      # 上流から消えたサービスは、選択肢の一覧に無いので、選んでいるものはここから出す (#1973)。
      services {
        id
        name
        logoUrl
        serviceId
        gone
        channelType {
          displayName
        }
      }
      excludeServices {
        id
        name
        logoUrl
        serviceId
        gone
        channelType {
          displayName
        }
      }
      genres {
        lv1
        lv2
      }
      excludeGenres {
        lv1
        lv2
      }
      timeRanges {
        weekdays
        startMinute
        durationMinutes
      }
      minDurationSeconds
      maxDurationSeconds
      freeOnly
      marks
      excludeMarks
    }
    settings {
      poolId
      fileNameTemplate
      startMarginSeconds
      endMarginSeconds
      priority
      joinSegments
      detectCm
      generateCaptions
      transcodePreset
      transcodeFrameRate
      cmDetector
    }
    validFrom
    validUntil
    avoidDuplicates
    duplicateWindowDays
    followEventRelay
    bundleSameEpisodes
    skipEarlierEpisodes
    group {
      id
    }
    activity {
      state
      missedCount
      lastRecorded {
        ruleKeyword
      }
    }
  }
`;

// sameRule は、2 つの入力が、保存すると同じルールになるかどうかを返す。
function sameRule(a: RuleForm, b: RuleForm) {
  // tenban は、同じ時刻でも画面と違う書き方 (0 の小数秒を省く) で返すので、文字列ではなく時刻で比較する。
  const comparable = (form: RuleForm) => ({
    ...toSaveInput(form),
    validFrom: form.validFrom === null ? null : Date.parse(form.validFrom),
    validUntil: form.validUntil === null ? null : Date.parse(form.validUntil),
  });

  return JSON.stringify(comparable(a)) === JSON.stringify(comparable(b));
}

// RuleEditor は、ルールを編集するフォームと、条件に一致する番組のプレビュー (設計書 4.3)。
export function RuleEditor({
  ruleId,
  deleted = false,
  initial,
  channelTypes,
  services,
  pools,
  defaultPoolId,
  groups,
  readOnly,
  authorship,
  stalled,
}: Props) {
  const { t } = useTranslation();
  const transcodePresets = useTranscodePresets();
  // zoneLabel は、有効期間を入れるタイムゾーンの呼び方。
  const zoneLabel = useTimeZoneLabel();
  const navigate = useNavigate();
  const listSearch = useLocation({ select: (location) => location.state.rulesSearch });
  const {
    form,
    outdated,
    dirty,
    set: setFields,
    markSent,
    forgetSent,
    reload,
  } = useSyncedForm(initial, sameRule);
  // 保存していない入力があれば、ほかの画面へ移る前と、タブを閉じる前に確認を出す (#2531)。
  // 保存や削除を終えて自分で移るときは、確認を出さない。
  const leaving = useRef(false);
  const blocker = useBlocker({
    shouldBlockFn: () => dirty && !leaving.current,
    enableBeforeUnload: () => dirty && !leaving.current,
    withResolver: true,
  });
  const [result, setResult] = useState<'saved' | 'error' | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [templateInvalid, setTemplateInvalid] = useState(false);
  // namingGroup は、新しいグループの名前を入れているかどうか。作る前に保存すると元のグループのままになるので、その間は保存させない。
  const [namingGroup, setNamingGroup] = useState(false);
  // previewPrograms は、プレビューに出ている番組。ファイル名のテンプレートを当てはめる番組の候補にする。
  const [previewPrograms, setPreviewPrograms] = useState<{ id: string; name: string }[]>([]);
  // rejected は、プレビューで tenban が拒んだ入力。今の入力と同じ間だけ、誤った行の下に理由を出す。
  const [rejected, setRejected] = useState<RejectedInput | null>(null);
  const [create, creating] = useMutation<RuleEditorCreateMutation>(graphql`
    mutation RuleEditorCreateMutation($input: RuleInput!) {
      createRule(input: $input) {
        id
      }
    }
  `);
  const [update, updating] = useMutation<RuleEditorUpdateMutation>(graphql`
    mutation RuleEditorUpdateMutation($id: ID!, $input: RuleInput!) {
      updateRule(id: $id, input: $input) {
        ...RuleEditor_rule
      }
    }
  `);
  const [remove, removing] = useMutation<RuleEditorDeleteMutation>(graphql`
    mutation RuleEditorDeleteMutation($id: ID!) {
      deleteRule(id: $id)
    }
  `);
  const input = toInput(form);
  // 録画ルールは、番組を選ぶ条件がなければ保存させない (#1501)。理由はフォームに出し、プレビューでは繰り返さない。
  const conditionsGiven = hasRuleTargets(form);
  // 有効期間は、開始が終了より前でなければ保存できない。tenban も同じ条件で拒む。
  const validityInvalid =
    form.validFrom !== null &&
    form.validUntil !== null &&
    Date.parse(form.validFrom) >= Date.parse(form.validUntil);
  const invalid = validityInvalid || durationsReversed(form) || templateInvalid;
  const set = (patch: Partial<RuleForm>) => {
    setResult(null);
    setFields(patch);
  };

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (
      readOnly ||
      input.name === '' ||
      !conditionsGiven ||
      invalid ||
      namingGroup ||
      creating ||
      updating
    ) {
      return;
    }
    setResult(null);
    const onError = () => setResult('error');
    const failed = (errors: readonly unknown[] | null | undefined) =>
      errors != null && errors.length > 0;
    if (ruleId === undefined) {
      create({
        variables: { input: toSaveInput(form) },
        onCompleted: (response, errors) => {
          if (failed(errors)) {
            setResult('error');

            return;
          }
          // 作ったルールの編集から戻っても、開いた一覧に戻れるよう、一覧のクエリを引き継ぐ (#2146)。
          leaving.current = true;
          void navigate({
            to: '/rules/$ruleId',
            params: { ruleId: response.createRule.id },
            state: listSearch === undefined ? undefined : { rulesSearch: listSearch },
          });
        },
        onError,
      });
    } else {
      markSent();
      update({
        variables: { id: ruleId, input: toSaveInput(form) },
        onCompleted: (_response, errors) => {
          if (failed(errors)) {
            forgetSent();
          }
          setResult(failed(errors) ? 'error' : 'saved');
        },
        onError: () => {
          forgetSent();
          onError();
        },
      });
    }
  };

  return (
    <Grid>
      <Grid.Col span={{ base: 12, md: 7 }}>
        <form onSubmit={submit}>
          <Fieldset disabled={readOnly} variant="unstyled">
            <Stack>
              {deleted && (
                <Alert color="amber" role="status">
                  {t('rules.deletedWhileEditing')}
                </Alert>
              )}
              {stalled !== undefined && !readOnly && !deleted && (
                <RuleRelaxations
                  rule={initial}
                  missedCount={stalled.missedCount}
                  ruleKeyword={stalled.ruleKeyword}
                  onApply={set}
                />
              )}
              <Card withBorder>
                <Stack gap="sm">
                  <CardTitle icon={SlidersHorizontal}>{t('rules.section.basic')}</CardTitle>
                  <TextInput
                    label={t('rules.name')}
                    value={form.name}
                    onChange={(e) => set({ name: e.currentTarget.value })}
                    required
                    maxLength={200}
                  />
                  <Textarea
                    label={t('rules.memo')}
                    value={form.memo}
                    onChange={(e) => set({ memo: e.currentTarget.value })}
                    maxLength={2000}
                    autosize
                    minRows={1}
                  />
                  <Switch
                    label={t('rules.enabled')}
                    checked={form.enabled}
                    onChange={(e) => set({ enabled: e.currentTarget.checked })}
                  />
                  {/* 一覧で、どのグループの見出しの下に並べるか (#1493)。照合には関わらない。 */}
                  <RuleGroupSelect
                    groups={groups}
                    value={form.groupId}
                    onChange={(groupId) => set({ groupId })}
                    onNamingChange={setNamingGroup}
                    disabled={readOnly}
                  />
                  {/* 番組の開始時刻が、この期間に入る番組だけを予約する (設計書 4.2)。空なら区切らない。 */}
                  <Stack gap={6}>
                    <Group grow align="flex-start">
                      <TextInput
                        type="date"
                        label={t('rules.validFrom')}
                        value={validFromDate(form.validFrom)}
                        onChange={(e) =>
                          set({ validFrom: fromValidFromDate(e.currentTarget.value) })
                        }
                      />
                      <TextInput
                        type="date"
                        label={t('rules.validUntil')}
                        value={validUntilDate(form.validUntil)}
                        onChange={(e) =>
                          set({ validUntil: fromValidUntilDate(e.currentTarget.value) })
                        }
                        error={validityInvalid ? t('rules.validityOrder') : undefined}
                      />
                    </Group>
                    <Text size="xs" c="dimmed">
                      {t('rules.validityDescription', { zone: zoneLabel })}
                    </Text>
                  </Stack>
                  {authorship !== undefined && <Authorship {...authorship} />}
                </Stack>
              </Card>
              <ConditionsFields
                value={form}
                onChange={set}
                channelTypes={channelTypes}
                services={services}
                keywordErrors={
                  rejected?.key === inputKey(input)
                    ? keywordErrorsOf(form, rejected.keywords)
                    : undefined
                }
              />
              <Card withBorder>
                <Stack gap="sm">
                  <CardTitle icon={Video}>{t('rules.section.recording')}</CardTitle>
                  <Group align="flex-end">
                    <Switch
                      label={t('rules.avoidDuplicates')}
                      checked={form.avoidDuplicates}
                      onChange={(e) => set({ avoidDuplicates: e.currentTarget.checked })}
                    />
                    {form.avoidDuplicates && (
                      <NumberInput
                        aria-label={t('rules.duplicateWindowDays')}
                        placeholder={t('rules.duplicateWindowDaysPlaceholder')}
                        size="xs"
                        w={160}
                        value={form.duplicateWindowDays ?? ''}
                        onChange={(value) =>
                          set({ duplicateWindowDays: typeof value === 'number' ? value : null })
                        }
                        min={1}
                        max={3650}
                        allowDecimal={false}
                        suffix={t('rules.days')}
                      />
                    )}
                  </Group>
                  <Switch
                    label={t('rules.bundleSameEpisodes')}
                    description={t('rules.bundleSameEpisodesDescription')}
                    checked={form.bundleSameEpisodes}
                    onChange={(e) => set({ bundleSameEpisodes: e.currentTarget.checked })}
                  />
                  <Switch
                    label={t('rules.skipEarlierEpisodes')}
                    description={t('rules.skipEarlierEpisodesDescription')}
                    checked={form.skipEarlierEpisodes}
                    onChange={(e) => set({ skipEarlierEpisodes: e.currentTarget.checked })}
                  />
                  <Switch
                    label={t('rules.followEventRelay')}
                    checked={form.followEventRelay}
                    onChange={(e) => set({ followEventRelay: e.currentTarget.checked })}
                  />
                  <PoolSelect
                    pools={pools}
                    value={form.settings.poolId}
                    onChange={(poolId) => set({ settings: { ...form.settings, poolId } })}
                    inheritedLabel={t('reservations.settings.poolInheritedDefault', {
                      value: defaultPoolId ?? t('admin.settings.poolAuto'),
                    })}
                  />
                  <InheritedFileNameTemplateField
                    label={t('fileNameTemplate.ruleLabel')}
                    description={t('fileNameTemplate.ruleDescription')}
                    value={form.settings.fileNameTemplate ?? ''}
                    onChange={(value) =>
                      set({
                        settings: {
                          ...form.settings,
                          fileNameTemplate: value === '' ? null : value,
                        },
                      })
                    }
                    programs={previewPrograms}
                    disabled={readOnly}
                    onInvalidChange={setTemplateInvalid}
                  />
                  <MarginFields
                    start={form.settings.startMarginSeconds}
                    end={form.settings.endMarginSeconds}
                    onChange={({ start, end }) =>
                      set({
                        settings: {
                          ...form.settings,
                          startMarginSeconds: start,
                          endMarginSeconds: end,
                        },
                      })
                    }
                  />
                  <DraftNumberInput
                    label={t('rules.priority')}
                    description={t('rules.priorityDescription')}
                    value={form.settings.priority}
                    onChange={(priority) => set({ settings: { ...form.settings, priority } })}
                    min={-10}
                    max={10}
                    allowDecimal={false}
                  />
                  <Select
                    label={t('rules.joinSegments')}
                    data={[
                      { value: joinDefault, label: t('rules.joinSegmentsDefault') },
                      { value: 'true', label: t('rules.joinSegmentsOn') },
                      { value: 'false', label: t('rules.joinSegmentsOff') },
                    ]}
                    value={
                      form.settings.joinSegments === null
                        ? joinDefault
                        : String(form.settings.joinSegments)
                    }
                    onChange={(value) =>
                      set({
                        settings: {
                          ...form.settings,
                          joinSegments:
                            value === null || value === joinDefault ? null : value === 'true',
                        },
                      })
                    }
                    allowDeselect={false}
                  />
                  <Select
                    label={t('rules.detectCm')}
                    data={[
                      { value: joinDefault, label: t('rules.detectCmDefault') },
                      { value: 'true', label: t('rules.detectCmOn') },
                      { value: 'false', label: t('rules.detectCmOff') },
                    ]}
                    value={
                      form.settings.detectCm === null ? joinDefault : String(form.settings.detectCm)
                    }
                    onChange={(value) =>
                      set({
                        settings: {
                          ...form.settings,
                          detectCm:
                            value === null || value === joinDefault ? null : value === 'true',
                        },
                      })
                    }
                    allowDeselect={false}
                  />
                  {/* 全体に従うなら、録画を終えるときの全体の設定で決める (#1682)。 */}
                  <Select
                    label={t('rules.generateCaptions')}
                    data={[
                      { value: joinDefault, label: t('rules.generateCaptionsDefault') },
                      { value: 'true', label: t('rules.generateCaptionsOn') },
                      { value: 'false', label: t('rules.generateCaptionsOff') },
                    ]}
                    value={
                      form.settings.generateCaptions === null
                        ? joinDefault
                        : String(form.settings.generateCaptions)
                    }
                    onChange={(value) =>
                      set({
                        settings: {
                          ...form.settings,
                          generateCaptions:
                            value === null || value === joinDefault ? null : value === 'true',
                        },
                      })
                    }
                    allowDeselect={false}
                  />
                  {/* 全体に従うなら、見分けるときの全体の設定で決める (#1505)。 */}
                  <Select
                    label={t('rules.cmDetector')}
                    data={[
                      { value: joinDefault, label: t('rules.detectCmDefault') },
                      { value: 'FFMPEG', label: t('admin.settings.cmDetectorFfmpeg') },
                      { value: 'LOGO', label: t('admin.settings.cmDetectorLogo') },
                    ]}
                    value={form.settings.cmDetector ?? joinDefault}
                    onChange={(value) =>
                      set({
                        settings: { ...form.settings, cmDetector: cmDetectorOf(value) },
                      })
                    }
                    allowDeselect={false}
                  />
                  {/* 全体に従うなら、録画を終えるときの全体の設定で決める (#1253)。 */}
                  <Select
                    label={t('rules.transcode')}
                    description={t('rules.transcodeHelp')}
                    data={[
                      { value: joinDefault, label: t('rules.transcodeDefault') },
                      ...transcodeOptions(t, transcodePresets),
                    ]}
                    value={
                      form.settings.transcodePreset === null
                        ? joinDefault
                        : optionOfPreset(form.settings.transcodePreset)
                    }
                    onChange={(value) =>
                      set({
                        settings: {
                          ...form.settings,
                          transcodePreset:
                            value === null || value === joinDefault ? null : presetOfOption(value),
                        },
                      })
                    }
                    allowDeselect={false}
                  />
                  {/* 全体に従うなら、録画を終えるときの全体の設定で決める (#1509)。 */}
                  <Select
                    label={t('rules.transcodeFrameRate')}
                    description={t('rules.transcodeFrameRateHelp')}
                    data={[
                      { value: joinDefault, label: t('rules.transcodeDefault') },
                      ...frameRateOptions(t),
                    ]}
                    value={form.settings.transcodeFrameRate ?? joinDefault}
                    onChange={(value) =>
                      set({
                        settings: {
                          ...form.settings,
                          transcodeFrameRate:
                            value === null || value === joinDefault ? null : value,
                        },
                      })
                    }
                    allowDeselect={false}
                  />
                </Stack>
              </Card>
              {!conditionsGiven && <Alert color="amber">{t('rules.noTargets')}</Alert>}
              {outdated && !deleted && (
                <Alert color="amber" role="status">
                  <Group justify="space-between" gap="xs">
                    <Text size="sm">{t('rules.outdated')}</Text>
                    <Button
                      size="compact-sm"
                      variant="light"
                      onClick={() => {
                        setResult(null);
                        reload();
                      }}
                    >
                      {t('rules.reload')}
                    </Button>
                  </Group>
                </Alert>
              )}
              {/* 応答を待つ間に入力を続けたら、続きは保存していないので、保存したとは伝えない。 */}
              {result === 'saved' && !dirty && !deleted && (
                <Alert color="teal" role="status">
                  {t('rules.saved')}
                </Alert>
              )}
              {result === 'error' && (
                <Alert color="red" role="alert">
                  {t('rules.saveError')}
                </Alert>
              )}
              {!readOnly && (
                <Group justify="flex-end" gap="xs">
                  <Button
                    type="submit"
                    loading={creating || updating}
                    disabled={input.name === '' || !conditionsGiven || invalid || namingGroup}
                  >
                    {deleted ? t('rules.saveAsNew') : t('rules.save')}
                  </Button>
                  {ruleId !== undefined && (
                    <MoreMenu name={input.name}>
                      <Menu.Item
                        color="red"
                        leftSection={<Trash2 size={16} aria-hidden />}
                        onClick={() => setDeleting(true)}
                      >
                        {t('rules.delete')}
                      </Menu.Item>
                    </MoreMenu>
                  )}
                </Group>
              )}
            </Stack>
          </Fieldset>
        </form>
      </Grid.Col>
      <Grid.Col span={{ base: 12, md: 5 }}>
        {/* 広い画面では、条件を変えながら結果を見られるよう、プレビューをスクロールしても見える位置に留める。 */}
        <Box className={classes.preview}>
          <RulePreview
            input={input}
            enabled={conditionsGiven}
            onPrograms={setPreviewPrograms}
            onRejected={setRejected}
          />
        </Box>
      </Grid.Col>
      {deleting && ruleId !== undefined && (
        <Modal opened onClose={() => setDeleting(false)} title={t('rules.deleteTitle')}>
          <Stack>
            <Text size="sm">{t('rules.deleteDescription')}</Text>
            <Group justify="flex-end">
              <Button variant="default" onClick={() => setDeleting(false)}>
                {t('reservations.cancel')}
              </Button>
              <Button
                color="red"
                loading={removing}
                onClick={() =>
                  remove({
                    variables: { id: ruleId },
                    onCompleted: (_response, errors) => {
                      if (errors != null && errors.length > 0) {
                        setDeleting(false);
                        setResult('error');

                        return;
                      }
                      leaving.current = true;
                      void navigate({ to: '/rules', search: listSearch ?? {} });
                    },
                    onError: () => {
                      setDeleting(false);
                      setResult('error');
                    },
                  })
                }
              >
                {t('rules.delete')}
              </Button>
            </Group>
          </Stack>
        </Modal>
      )}
      {blocker.status === 'blocked' && (
        <Modal opened onClose={blocker.reset} title={t('rules.leaveTitle')}>
          <Stack>
            <Text size="sm">{t('rules.leaveDescription')}</Text>
            <Group justify="flex-end">
              <Button variant="default" onClick={blocker.reset}>
                {t('rules.leaveStay')}
              </Button>
              <Button color="red" onClick={blocker.proceed}>
                {t('rules.leaveDiscard')}
              </Button>
            </Group>
          </Stack>
        </Modal>
      )}
    </Grid>
  );
}
