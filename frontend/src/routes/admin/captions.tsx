import {
  ActionIcon,
  Anchor,
  Box,
  Button,
  Card,
  Code,
  Group,
  Image,
  Stack,
  Table,
  Text,
  TextInput,
  useComputedColorScheme,
} from '@mantine/core';
import { Trash2, FileText, ListPlus, Replace } from 'lucide-react';
import { EmptyState, DataTable, zonedFormat, CardTitle, useConfirm } from '../../futon';
import { createFileRoute, Link } from '@tanstack/react-router';
import { startTransition, useState, useTransition } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useRelayEnvironment } from 'react-relay';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';

import { useDataChanges } from '../../changes/DataChanges';
import { AdminPage } from '../../admin/AdminPage';
import { UpdatedAt } from '../../admin/UpdatedAt';
import { AutoSaveTextInput } from '../../settings/AutoSaveFields';
import { mutate } from '../../settings/mutate';
import { useAutoSave } from '../../settings/useAutoSave';
import { drcsImage, maxDRCSText, validDRCSText } from '../../yunomi/drcs';
import { settingsErrorMessage } from '../../settings/errors';
import type { captionsBackfillMutation } from './__generated__/captionsBackfillMutation.graphql';
import type { captionsBackfillQuery } from './__generated__/captionsBackfillQuery.graphql';
import type { captionsMutation } from './__generated__/captionsMutation.graphql';
import type { captionsQuery } from './__generated__/captionsQuery.graphql';
import type { captionsCollectedQuery } from './__generated__/captionsCollectedQuery.graphql';
import type { captionsRegisterMutation } from './__generated__/captionsRegisterMutation.graphql';

export const Route = createFileRoute('/admin/captions')({
  staticData: { narrow: true, settingsNav: true },
  component: CaptionsPage,
});

// CaptionsPage は、字幕を扱う、管理者向けの画面 (#825、#2218、設計書 7.4、10.3)。
// 字幕の外字 (DRCS) を文字に置き換えるテーブルを変え、既にある録画の放送の字幕の文を取り出す。
// 外字は、字幕を見ている画面の字幕の履歴からも登録できる。ここでは、登録したテーブルを見直し、修正したり消したりする。
function CaptionsPage() {
  const { t } = useTranslation();

  return (
    <AdminPage title={t('admin.captions.title')}>
      <Stack gap="md">
        <DRCSReplacements />
        <CollectedDRCS />
        <ARIBCaptionBackfill />
      </Stack>
    </AdminPage>
  );
}

const backfillQuery = graphql`
  query captionsBackfillQuery {
    aribCaptionBackfill {
      pending
      queued
    }
  }
`;

// ARIBCaptionBackfill は、放送の字幕の文 (ARIB 字幕) を取り出していない録画の数を出し、取り出すジョブをまとめて入れる (#2218)。
// 取り出すジョブを足す前に録った録画も、字幕の文で探せるようにするためである。kotatsu admin extract-arib-captions と同じ操作。
function ARIBCaptionBackfill() {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  const [fetchKey, setFetchKey] = useState(0);
  const data = useLazyLoadQuery<captionsBackfillQuery>(
    backfillQuery,
    {},
    { fetchKey, fetchPolicy: 'store-and-network' },
  );
  const { pending, queued } = data.aribCaptionBackfill;
  // queuing は、入れている途中かどうか。続けて押して、重ねて送らないようにする。
  const [queuing, setQueuing] = useState(false);
  // refreshing は、入れた後に数を読み直している途中かどうか。読み直すまでは前の数が出ているので、押させない。
  const [refreshing, startRefresh] = useTransition();
  // result は、最後に押した結果。入れた数か、失敗したときの文。
  const [result, setResult] = useState<{ queued: number } | { error: string } | null>(null);

  const extract = () => {
    setQueuing(true);
    setResult(null);
    mutate<captionsBackfillMutation>(
      environment,
      graphql`
        mutation captionsBackfillMutation {
          extractARIBCaptions
        }
      `,
      {},
    )
      .then((response) => setResult({ queued: response.extractARIBCaptions }))
      .catch((error: unknown) => setResult({ error: settingsErrorMessage(t, error) }))
      .finally(() => {
        // 読み直した数が出るまで、入れている途中のままにする。
        startRefresh(() => {
          setQueuing(false);
          setFetchKey((key) => key + 1);
        });
      });
  };

  return (
    <Card withBorder>
      <Stack gap="xs">
        <CardTitle icon={FileText}>{t('admin.captions.backfill')}</CardTitle>
        <Text size="sm" c="dimmed">
          {t('admin.captions.backfillHelp')}
        </Text>
        <Text size="sm">
          {t('admin.captions.backfillPending', { count: pending })}
          {queued > 0 && t('admin.captions.backfillWaiting', { count: queued })}
        </Text>
        <Group gap="xs">
          {/* ジョブを待っていない録画がなければ、押しても入れるものがないので押させない。 */}
          <Button
            size="xs"
            variant="default"
            disabled={pending - queued <= 0 || queuing || refreshing}
            onClick={extract}
          >
            {t('admin.captions.backfillRun')}
          </Button>
        </Group>
        {result !== null &&
          ('error' in result ? (
            <Text size="sm" c="red" role="alert">
              {result.error}
            </Text>
          ) : (
            <Text size="sm" role="status">
              {t('admin.captions.backfillQueued', { count: result.queued })}
            </Text>
          ))}
      </Stack>
    </Card>
  );
}

const query = graphql`
  query captionsQuery {
    systemSettings {
      drcsReplacements {
        md5
        text
      }
      updatedAt
    }
  }
`;

const md5Pattern = /^[0-9a-f]{32}$/i;

// DRCSReplacements は、外字の置き換えのテーブル。置き換える文字は欄を離れたときか Enter で、消すのと足すのは押したらすぐ、
// その外字だけを保存する (#1740)。テーブルを丸ごと送らないのは、ほかの画面 (字幕の履歴) や管理者が登録したものを、
// 古いテーブルで上書きして消さないためである。
function DRCSReplacements() {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  const [fetchKey, setFetchKey] = useState(0);
  // ほかの管理者が変えたら、読み直す (#869)。
  const adminChanges = useDataChanges(['ADMIN']);
  const data = useLazyLoadQuery<captionsQuery>(
    query,
    {},
    { fetchKey: `${fetchKey}:${adminChanges}`, fetchPolicy: 'store-and-network' },
  );
  const { save } = useAutoSave();
  const settings = data.systemSettings;
  const rows = settings.drcsReplacements;
  const [md5, setMD5] = useState('');
  const [text, setText] = useState('');
  // adding は、足している途中かどうか。続けて押して、同じ外字を重ねて送らないようにする。
  const [adding, setAdding] = useState(false);
  const newValid =
    md5Pattern.test(md5) &&
    validDRCSText(text) &&
    !rows.some((row) => row.md5 === md5.toLowerCase());
  const textError = (value: string) =>
    validDRCSText(value) ? null : t('admin.captions.textInvalid', { max: maxDRCSText });

  const { confirm, modal } = useConfirm();

  // saveChange は、外字 1 つの置き換えを保存する。text が null なら、消す。
  const saveChange = (change: { md5: string; text: string | null }) =>
    save(async () => {
      await mutate<captionsMutation>(
        environment,
        graphql`
          mutation captionsMutation($input: SystemSettingsInput!) {
            updateSystemSettings(input: $input) {
              updatedAt
            }
          }
        `,
        { input: { drcsReplacements: [change] } },
      );
      startTransition(() => setFetchKey((key) => key + 1));
    });

  const add = () => {
    setAdding(true);
    void saveChange({ md5: md5.toLowerCase(), text }).then((ok) => {
      setAdding(false);
      // 足せなかったら、入れた値を残し、やり直せるようにする。
      if (ok) {
        setMD5('');
        setText('');
      }
    });
  };

  return (
    <Stack gap="md">
      {modal}
      <Card withBorder>
        <Stack gap="xs">
          <CardTitle icon={Replace}>{t('admin.captions.drcs')}</CardTitle>
          <Text size="sm" c="dimmed">
            {t('admin.captions.drcsHelp')}
          </Text>
          <Group gap="xs" align="flex-end">
            <TextInput
              size="xs"
              style={{ flex: '1 1 300px' }}
              label={t('admin.captions.md5')}
              value={md5}
              onChange={(event) => setMD5(event.currentTarget.value.trim())}
            />
            <TextInput
              size="xs"
              w={100}
              label={t('admin.captions.text')}
              value={text}
              onChange={(event) => setText(event.currentTarget.value)}
            />
            <Button size="xs" variant="default" disabled={!newValid || adding} onClick={add}>
              {t('admin.captions.add')}
            </Button>
          </Group>
          {rows.length === 0 ? (
            <EmptyState icon={Replace} title={t('admin.captions.empty')} noHint="add-form" />
          ) : (
            <DataTable>
              <Table.Thead>
                <Table.Tr>
                  <Table.Th>{t('admin.captions.md5')}</Table.Th>
                  <Table.Th>{t('admin.captions.text')}</Table.Th>
                  <Table.Th />
                </Table.Tr>
              </Table.Thead>
              <Table.Tbody>
                {rows.map((row) => (
                  <Table.Tr key={row.md5}>
                    <Table.Td>
                      <Code fz="xs">{row.md5}</Code>
                    </Table.Td>
                    <Table.Td>
                      <AutoSaveTextInput
                        size="xs"
                        w={160}
                        aria-label={t('admin.captions.text')}
                        trim={false}
                        validate={textError}
                        value={row.text}
                        onSave={(value) => saveChange({ md5: row.md5, text: value })}
                      />
                    </Table.Td>
                    <Table.Td>
                      <ActionIcon
                        variant="subtle"
                        color="red"
                        aria-label={t('admin.captions.remove')}
                        onClick={() =>
                          confirm({
                            title: t('admin.captions.removeTitle'),
                            message: t('admin.captions.removeConfirm', { text: row.text }),
                            confirmLabel: t('admin.captions.remove'),
                            onConfirm: () => void saveChange({ md5: row.md5, text: null }),
                          })
                        }
                      >
                        <Trash2 size={18} aria-hidden />
                      </ActionIcon>
                    </Table.Td>
                  </Table.Tr>
                ))}
              </Table.Tbody>
            </DataTable>
          )}
        </Stack>
      </Card>

      <UpdatedAt updatedAt={settings.updatedAt} />
    </Stack>
  );
}

const collectedQuery = graphql`
  query captionsCollectedQuery {
    unknownDrcs {
      md5
      width
      height
      depth
      pattern
      occurrences
      lastSeenAt
      firstRecordingId
    }
  }
`;

const lastSeenFormat = zonedFormat({
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// decodePattern は、Base64 の外字の画像を ArrayBuffer にする。
function decodePattern(pattern: string): ArrayBuffer {
  const binary = atob(pattern);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) {
    bytes[i] = binary.charCodeAt(i);
  }

  return bytes.buffer;
}

// CollectedDRCS は、サーバーが集めた、置き換えられなかった外字の一覧 (#2926)。字幕の文を取り出した録画と、家族が見ている画面の字幕と
// 文字スーパーに出たものを、出た回数の多い順に出す。置き換える文字を書いた外字を、まとめて登録する。
function CollectedDRCS() {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  const scheme = useComputedColorScheme('light');
  const [fetchKey, setFetchKey] = useState(0);
  // ほかの管理者が登録したら、読み直す (#869)。
  const adminChanges = useDataChanges(['ADMIN']);
  const data = useLazyLoadQuery<captionsCollectedQuery>(
    collectedQuery,
    {},
    { fetchKey: `${fetchKey}:${adminChanges}`, fetchPolicy: 'store-and-network' },
  );
  const glyphs = data.unknownDrcs;
  // texts は、外字ごとに書いた、置き換える文字。
  const [texts, setTexts] = useState<Record<string, string>>({});
  const [registering, setRegistering] = useState(false);
  const [result, setResult] = useState<{ registered: number } | { error: string } | null>(null);
  const written = glyphs.filter((glyph) => (texts[glyph.md5] ?? '') !== '');
  const valid = written.length > 0 && written.every((glyph) => validDRCSText(texts[glyph.md5]!));
  const color = scheme === 'dark' ? '#fff' : '#000';

  const register = () => {
    setRegistering(true);
    setResult(null);
    // 書いた外字だけを送る。サーバーが今のテーブルに足すので、ほかの画面や管理者の登録を消さない。
    const changes = written.map((glyph) => ({ md5: glyph.md5, text: texts[glyph.md5]! }));
    mutate<captionsRegisterMutation>(
      environment,
      graphql`
        mutation captionsRegisterMutation($input: SystemSettingsInput!) {
          updateSystemSettings(input: $input) {
            drcsReplacements {
              md5
              text
            }
            updatedAt
          }
        }
      `,
      { input: { drcsReplacements: changes } },
    )
      .then(() => {
        setResult({ registered: changes.length });
        // 送った外字の文字だけを消す。
        setTexts((current) =>
          Object.fromEntries(
            Object.entries(current).filter(
              ([key]) => !changes.some((change) => change.md5 === key),
            ),
          ),
        );
      })
      .catch((error: unknown) => setResult({ error: settingsErrorMessage(t, error) }))
      .finally(() => {
        setRegistering(false);
        startTransition(() => setFetchKey((key) => key + 1));
      });
  };

  return (
    <Card withBorder>
      <Stack gap="xs">
        <CardTitle icon={ListPlus}>{t('admin.captions.collected')}</CardTitle>
        <Text size="sm" c="dimmed">
          {t('admin.captions.collectedHelp')}
        </Text>
        {glyphs.length === 0 ? (
          <EmptyState
            icon={ListPlus}
            title={t('admin.captions.collectedEmpty')}
            noHint="no-action"
          />
        ) : (
          // 登録しない外字 (ロゴなど) が溜まっても、画面を押し下げすぎないよう、高さを抑える。
          <Box mah={480} style={{ overflowY: 'auto', overscrollBehavior: 'contain' }}>
            <DataTable>
              <Table.Thead>
                <Table.Tr>
                  <Table.Th />
                  <Table.Th>{t('admin.captions.text')}</Table.Th>
                  <Table.Th>{t('admin.captions.occurrences')}</Table.Th>
                  <Table.Th>{t('admin.captions.lastSeen')}</Table.Th>
                  <Table.Th>{t('admin.captions.firstRecording')}</Table.Th>
                </Table.Tr>
              </Table.Thead>
              <Table.Tbody>
                {glyphs.map((glyph) => {
                  const text = texts[glyph.md5] ?? '';
                  const recordingId = glyph.firstRecordingId ?? null;

                  return (
                    <Table.Tr key={glyph.md5}>
                      <Table.Td>
                        <CollectedGlyphImage glyph={glyph} color={color} />
                      </Table.Td>
                      <Table.Td>
                        <TextInput
                          size="xs"
                          w={100}
                          aria-label={t('admin.captions.textOf', { md5: glyph.md5 })}
                          value={text}
                          disabled={registering}
                          error={
                            text !== '' && !validDRCSText(text)
                              ? t('admin.captions.textInvalid', { max: maxDRCSText })
                              : undefined
                          }
                          onChange={(event) => {
                            const value = event.currentTarget.value;
                            setTexts((current) => ({ ...current, [glyph.md5]: value }));
                          }}
                        />
                      </Table.Td>
                      <Table.Td>{glyph.occurrences}</Table.Td>
                      <Table.Td>{lastSeenFormat.format(Date.parse(glyph.lastSeenAt))}</Table.Td>
                      <Table.Td>
                        {recordingId !== null && (
                          <Anchor
                            size="xs"
                            renderRoot={(props) => (
                              <Link
                                {...props}
                                to="/recordings/$recordingId"
                                params={{ recordingId }}
                              />
                            )}
                          >
                            {t('admin.captions.openRecording')}
                          </Anchor>
                        )}
                      </Table.Td>
                    </Table.Tr>
                  );
                })}
              </Table.Tbody>
            </DataTable>
          </Box>
        )}
        {glyphs.length > 0 && (
          <Group gap="xs">
            <Button size="xs" variant="default" disabled={!valid || registering} onClick={register}>
              {t('admin.captions.registerAll', { count: written.length })}
            </Button>
          </Group>
        )}
        {result !== null &&
          ('error' in result ? (
            <Text size="sm" c="red" role="alert">
              {result.error}
            </Text>
          ) : (
            <Text size="sm" role="status">
              {t('admin.captions.registered', { count: result.registered })}
            </Text>
          ))}
      </Stack>
    </Card>
  );
}

// CollectedGlyphImage は、集めた外字の画像。置き換える文字を書くたびに描き直さないよう、行と分けて、外字と色が変わったときだけ作る。
// React Compiler がメモ化する (#1684)。サーバーの depth は階調の数なので、描く関数が読む 1 画素のビット数に変える。
function CollectedGlyphImage({
  glyph,
  color,
}: {
  glyph: { md5: string; width: number; height: number; depth: number; pattern: string };
  color: string;
}) {
  const image = drcsImage(
    {
      md5: glyph.md5,
      width: glyph.width,
      height: glyph.height,
      depth: Math.log2(glyph.depth),
      binary: decodePattern(glyph.pattern),
    },
    color,
  );

  return (
    <Image
      src={image}
      alt={glyph.md5}
      title={glyph.md5}
      w={glyph.width * 2}
      h={glyph.height * 2}
      fit="contain"
      style={{ imageRendering: 'pixelated' }}
    />
  );
}
