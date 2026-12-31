import futonClasses from '../futon/pressable.module.css';
import {
  Anchor,
  Code,
  Group,
  Loader,
  Select,
  Stack,
  Table,
  Text,
  TextInput,
  UnstyledButton,
  Skeleton,
} from '@mantine/core';
import { DataTable, InfoField } from '../futon';
import {
  Suspense,
  useEffect,
  useRef,
  useState,
  type ChangeEvent,
  type FocusEvent,
  type KeyboardEvent,
} from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, useRelayEnvironment } from 'react-relay';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';

import type { FileNameTemplateFieldDefaultQuery } from './__generated__/FileNameTemplateFieldDefaultQuery.graphql';
import type { FileNameTemplateFieldHelpQuery } from './__generated__/FileNameTemplateFieldHelpQuery.graphql';
import type { FileNameTemplateFieldPreviewQuery } from './__generated__/FileNameTemplateFieldPreviewQuery.graphql';

// sampleProgram は、当てはめる番組の選択で、見本の番組を表す値。
const sampleProgram = 'sample';
// debounceMs は、入力が止まってからプレビューを取るまでの時間。
const debounceMs = 400;

const previewQuery = graphql`
  query FileNameTemplateFieldPreviewQuery($template: String!, $program: ID) {
    previewFileName(template: $template, program: $program) {
      fileName
      error
    }
  }
`;

type Props = {
  label: string;
  description?: string;
  // info は、欄の名前の横の info のアイコンを押したときに出す説明。
  info?: string;
  value: string;
  onChange: (value: string) => void;
  // fallback は、空のときに使うテンプレート。空を許さない入力欄では渡さない。
  fallback?: string;
  // programs は、当てはめる番組の候補。見本の番組のほかに選べる。
  programs?: readonly { id: string; name: string }[];
  disabled?: boolean;
  // onCommit は、入力を確定したとき (欄を離れた、Enter を押した、よく使うテンプレートで置き換えた) に、その値で呼ぶ。
  // 変えたらすぐ保存する設定の画面 (#1740) で使う。
  onCommit?: (value: string) => void;
  // error は、欄の下に出す、保存できない理由。
  error?: string;
  // onInvalidChange は、入力したテンプレートが誤りと分かっているかどうかを伝える。保存のボタンを押せなくするのに使う。
  // 確認している途中と、確認できなかったときは、誤りとしない。
  onInvalidChange?: (invalid: boolean) => void;
};

// FileNameTemplateField は、ファイル名のテンプレートの入力欄 (設計書 4.7)。入力が止まったら、番組を当てはめたファイル名を
// サーバーで求めて示し、Go のテンプレートを書かない利用者のために、使える書き方をテーブルにして示す。
export function FileNameTemplateField({
  label,
  description,
  info,
  value,
  onChange,
  fallback,
  programs = [],
  disabled = false,
  onCommit,
  error,
  onInvalidChange,
}: Props) {
  const { t } = useTranslation();
  const inputRef = useRef<HTMLInputElement | null>(null);
  const [helpOpened, setHelpOpened] = useState(false);
  const [program, setProgram] = useState(sampleProgram);
  // 候補から消えた番組を選んだままにしない。
  const programId = programs.some((p) => p.id === program) ? program : null;
  // 変えられない利用者 (視聴者ロールのユーザー) は、プレビューを使えないので求めない。
  const template = value === '' ? (fallback ?? '') : value;
  const preview = usePreview(template, programId, !disabled);
  // テンプレートの構文の誤りは入力のエラーとして結び付ける (#2552)。保存できない理由があれば、そちらを先に出す。
  // 空のときに当てはめる既定値の誤りは、この欄の入力の誤りではないので、不正としない。
  const templateError =
    value !== '' && preview.result?.kind === 'invalid'
      ? t('fileNameTemplate.invalid', { error: preview.result.error })
      : undefined;
  const invalid = templateError !== undefined;
  useEffect(() => {
    onInvalidChange?.(invalid);

    // 欄がなくなったら、直せない誤りで保存を止めたままにしない。
    return () => onInvalidChange?.(false);
  }, [invalid, onInvalidChange]);
  // commit は、入力を確定する。誤りと分かっているテンプレートは、保存しても拒否されるので、確定しない。
  const commit = (next: string) => {
    if (!invalid) {
      onCommit?.(next);
    }
  };

  // insert は、カーソルの位置に snippet を差し込む。
  const insert = (snippet: string) => {
    const input = inputRef.current;
    const start = input?.selectionStart ?? value.length;
    const end = input?.selectionEnd ?? value.length;
    onChange(value.slice(0, start) + snippet + value.slice(end));
    requestAnimationFrame(() => {
      input?.focus();
      input?.setSelectionRange(start + snippet.length, start + snippet.length);
    });
  };

  const input = {
    ref: inputRef,
    placeholder: fallback,
    ff: 'monospace',
    value,
    onChange: (event: ChangeEvent<HTMLInputElement>) => onChange(event.currentTarget.value),
    onBlur: (event: FocusEvent<HTMLInputElement>) => commit(event.currentTarget.value),
    onKeyDown: (event: KeyboardEvent<HTMLInputElement>) => {
      if (event.key === 'Enter' && !event.nativeEvent.isComposing) {
        commit(event.currentTarget.value);
      }
    },
    error: error ?? templateError,
    disabled,
  };

  return (
    <Stack gap={4}>
      {info === undefined ? (
        <TextInput {...input} label={label} description={description} />
      ) : (
        <InfoField name={label} info={info}>
          {(id) => <TextInput {...input} id={id} />}
        </InfoField>
      )}
      {/* 例を求める間に下の欄がずれないよう、例の 1 行分の高さを空けておく。 */}
      <Group gap="xs" align="center" wrap="nowrap" mih={disabled ? undefined : 20}>
        {/* 変えられない利用者 (視聴者ロールのユーザー) は、プレビューを使えないので出さない。 */}
        {!disabled && (
          <Preview
            result={preview.result}
            loading={preview.loading}
            inputInvalid={templateError !== undefined}
          />
        )}
        {programs.length > 0 && (
          <Select
            size="xs"
            w={220}
            aria-label={t('fileNameTemplate.program')}
            allowDeselect={false}
            data={[
              { value: sampleProgram, label: t('fileNameTemplate.sample') },
              ...programs.map((p) => ({ value: p.id, label: p.name })),
            ]}
            value={programId ?? sampleProgram}
            disabled={disabled}
            onChange={(next) => setProgram(next ?? sampleProgram)}
          />
        )}
      </Group>
      <Anchor
        component="button"
        type="button"
        size="xs"
        style={{ alignSelf: 'flex-start' }}
        onClick={() => setHelpOpened((o) => !o)}
      >
        {helpOpened ? t('fileNameTemplate.hideHelp') : t('fileNameTemplate.showHelp')}
      </Anchor>
      {helpOpened && (
        <Suspense fallback={<Loader size="xs" />}>
          <Help
            onInsert={insert}
            onReplace={(template) => {
              onChange(template);
              // 置き換えでは欄にフォーカスが戻らず、欄を離れたときの確定が来ないので、ここで確定する。
              onCommit?.(template);
            }}
            disabled={disabled}
          />
        </Suspense>
      )}
    </Stack>
  );
}

// InheritedFileNameTemplateField は、空なら全体の既定値に従う入力欄。既定値を読み、空のときに当てはめる。
// 既定値を読む間は、ここだけを待たせ、まわりのフォームの入力を失わないようにする。
export function InheritedFileNameTemplateField(props: Omit<Props, 'fallback'>) {
  return (
    <Suspense fallback={<Skeleton h={130} />}>
      <WithDefault {...props} />
    </Suspense>
  );
}

function WithDefault(props: Omit<Props, 'fallback'>) {
  const data = useLazyLoadQuery<FileNameTemplateFieldDefaultQuery>(
    graphql`
      query FileNameTemplateFieldDefaultQuery {
        systemSettings {
          recordingDefaults {
            fileNameTemplate
          }
        }
      }
    `,
    {},
    { fetchPolicy: 'store-or-network' },
  );

  return (
    <FileNameTemplateField
      {...props}
      fallback={data.systemSettings.recordingDefaults.fileNameTemplate}
    />
  );
}

// PreviewResult は、プレビューの結果。テンプレートの誤り (invalid) と、問い合わせの失敗 (failed) を分ける (#2552)。
// template は、その結果を求めたテンプレート。入力が変わった後に、前のテンプレートの結果を使わないために持つ。
type PreviewResult = { template: string } & (
  | { kind: 'ok'; fileName: string | null }
  | { kind: 'invalid'; error: string }
  | { kind: 'failed' }
);

// usePreview は、入力が止まったら、テンプレートを当てはめたファイル名をサーバーで求める。enabled でなければ求めない。
function usePreview(template: string, program: string | null, enabled: boolean) {
  const environment = useRelayEnvironment();
  const [result, setResult] = useState<PreviewResult | null>(null);
  const [loading, setLoading] = useState(false);

  // 求めないときは、描く間に読み込み中と結果を消す (#2626)。
  const idle = !enabled || template.trim() === '';
  if (idle && (loading || result !== null)) {
    setLoading(false);
    setResult(null);
  }
  useEffect(() => {
    if (!enabled || template.trim() === '') {
      return;
    }
    let cancelled = false;
    const timer = setTimeout(() => {
      setLoading(true);
      fetchQuery<FileNameTemplateFieldPreviewQuery>(
        environment,
        previewQuery,
        { template, program },
        { fetchPolicy: 'network-only' },
      )
        .toPromise()
        .then(
          (data) => {
            if (!cancelled && data !== undefined) {
              const error = data.previewFileName.error ?? null;
              setResult(
                error === null
                  ? { template, kind: 'ok', fileName: data.previewFileName.fileName ?? null }
                  : { template, kind: 'invalid', error },
              );
            }
          },
          () => {
            if (!cancelled) {
              setResult({ template, kind: 'failed' });
            }
          },
        )
        .finally(() => {
          if (!cancelled) {
            setLoading(false);
          }
        });
    }, debounceMs);

    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [template, program, enabled, environment]);

  // 入力が変わってから次の結果が来るまでは、前のテンプレートの結果を使わない。
  return { result: result?.template === template ? result : null, loading };
}

// Preview は、テンプレートを当てはめたファイル名か、ファイル名の例を求められなかったことを示す。
// テンプレートの誤りは入力したテンプレートなら入力欄のエラーとして出すので、ここでは出さない (inputInvalid)。
// 空のときに当てはめる既定値の誤りは、入力の誤りではないので、ここに出す。
function Preview({
  result,
  loading,
  inputInvalid,
}: {
  result: PreviewResult | null;
  loading: boolean;
  inputInvalid: boolean;
}) {
  const { t } = useTranslation();

  if (result === null || (result.kind === 'invalid' && inputInvalid)) {
    return loading ? <Loader size="xs" /> : null;
  }
  if (result.kind === 'invalid') {
    return (
      <Text size="xs" c="red" style={{ flex: 1 }}>
        {t('fileNameTemplate.invalid', { error: result.error })}
      </Text>
    );
  }
  if (result.kind === 'failed') {
    // 通信の失敗はテンプレートの誤りではないので、入力を不正としない。
    return (
      <Text size="xs" c="dimmed" style={{ flex: 1 }}>
        {t('fileNameTemplate.previewError')}
      </Text>
    );
  }

  return (
    <Text size="xs" c="dimmed" style={{ flex: 1, wordBreak: 'break-all' }}>
      {t('fileNameTemplate.preview')} <Code>{result.fileName}</Code>
    </Text>
  );
}

// Help は、使える書き方のテーブルと、よく使うテンプレートを示す。行を押すとカーソルの位置に差し込み、よく使うテンプレートを押すと置き換える。
function Help({
  onInsert,
  onReplace,
  disabled,
}: {
  onInsert: (snippet: string) => void;
  onReplace: (template: string) => void;
  disabled: boolean;
}) {
  const { t } = useTranslation();
  const data = useLazyLoadQuery<FileNameTemplateFieldHelpQuery>(
    graphql`
      query FileNameTemplateFieldHelpQuery {
        fileNameTemplateHelp {
          items {
            snippet
            description
            example
          }
          presets {
            name
            template
            example
          }
        }
      }
    `,
    {},
    { fetchPolicy: 'store-or-network' },
  );
  const help = data.fileNameTemplateHelp;

  return (
    <Stack gap="xs">
      <Text size="xs" c="dimmed">
        {t('fileNameTemplate.helpNote')}
      </Text>
      <DataTable fz="xs" verticalSpacing={4}>
        <Table.Thead>
          <Table.Tr>
            <Table.Th>{t('fileNameTemplate.snippet')}</Table.Th>
            <Table.Th>{t('fileNameTemplate.meaning')}</Table.Th>
            <Table.Th>{t('fileNameTemplate.example')}</Table.Th>
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {help.items.map((item) => (
            <Table.Tr key={item.snippet}>
              <Table.Td>
                <UnstyledButton
                  className={futonClasses.pressable}
                  disabled={disabled}
                  onClick={() => onInsert(item.snippet)}
                  aria-label={t('fileNameTemplate.insert', { snippet: item.snippet })}
                >
                  <Code>{item.snippet}</Code>
                </UnstyledButton>
              </Table.Td>
              <Table.Td>{item.description}</Table.Td>
              <Table.Td>{item.example}</Table.Td>
            </Table.Tr>
          ))}
        </Table.Tbody>
      </DataTable>
      <Text size="xs" fw={700}>
        {t('fileNameTemplate.presets')}
      </Text>
      {help.presets.map((preset) => (
        <UnstyledButton
          key={preset.name}
          disabled={disabled}
          onClick={() => onReplace(preset.template)}
          aria-label={t('fileNameTemplate.usePreset', { name: preset.name })}
        >
          <Stack gap={0}>
            <Text size="xs">{preset.name}</Text>
            <Code block>{preset.template}</Code>
            <Text size="xs" c="dimmed">
              {preset.example}
            </Text>
          </Stack>
        </UnstyledButton>
      ))}
    </Stack>
  );
}
