import { Alert, Button, Checkbox, Group, Modal, Stack, TextInput } from '@mantine/core';
import { Captions, Tv } from 'lucide-react';
import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';

import { ServiceMultiSelect, type ServiceOption } from '../conditions/ConditionsFields';
import { withSelectedServices } from '../conditions/goneServices';
import { graphQLErrorDetails } from '../relay/environment';
import type { KeywordDialogCreateMutation } from './__generated__/KeywordDialogCreateMutation.graphql';
import type { KeywordDialogUpdateMutation } from './__generated__/KeywordDialogUpdateMutation.graphql';

// maxCaptionKeywords は、1 ユーザーが持てる字幕キーワードの数の上限 (設計書 付録 A)。tenban も同じ数で拒む。
export const maxCaptionKeywords = 50;

// maxTextLength は、語の長さの上限。tenban も同じ長さで拒む。
const maxTextLength = 1000;

// EditedKeyword は、編集する字幕キーワード。
export type EditedKeyword = {
  readonly id: string;
  readonly text: string;
  readonly regexp: boolean;
  readonly caseSensitive: boolean;
  readonly services: readonly ServiceOption[];
};

type Failure = 'limit' | 'invalid' | 'error';

// KeywordDialog は、字幕キーワードを登録するか、keyword を編集するダイアログ (設計書 6.6)。開くたびに作り直して使う。
export function KeywordDialog({
  keyword,
  services,
  onClose,
  onSaved,
}: {
  keyword: EditedKeyword | null;
  services: readonly ServiceOption[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t } = useTranslation();
  const [text, setText] = useState(keyword?.text ?? '');
  const [regexp, setRegexp] = useState(keyword?.regexp ?? false);
  const [caseSensitive, setCaseSensitive] = useState(keyword?.caseSensitive ?? false);
  const [serviceIds, setServiceIds] = useState(keyword?.services.map(({ id }) => id) ?? []);
  const [failure, setFailure] = useState<Failure | null>(null);
  const [create, creating] = useMutation<KeywordDialogCreateMutation>(graphql`
    mutation KeywordDialogCreateMutation($input: CaptionKeywordSettingsInput!) {
      createCaptionKeyword(input: $input) {
        id
      }
    }
  `);
  const [update, updating] = useMutation<KeywordDialogUpdateMutation>(graphql`
    mutation KeywordDialogUpdateMutation($id: ID!, $input: CaptionKeywordSettingsInput!) {
      updateCaptionKeyword(id: $id, input: $input) {
        id
        text
        regexp
        caseSensitive
        services {
          id
          # 画面の放送局の一覧 (services) では読まないので、ここで読まないと、足した放送局の値が欠けたままになる。
          gone
        }
      }
    }
  `);
  const saving = creating || updating;
  // rematched は、保存すると、前の語の場面が消えるかどうか。
  const rematched =
    keyword !== null &&
    (text !== keyword.text || regexp !== keyword.regexp || caseSensitive !== keyword.caseSensitive);
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (text.trim() === '' || saving) {
      return;
    }
    setFailure(null);
    const input = { text, regexp, caseSensitive, serviceIds };
    const onCompleted = (_response: unknown, errors: readonly unknown[] | null) => {
      if (errors != null && errors.length > 0) {
        setFailure('error');

        return;
      }
      onSaved();
      onClose();
    };
    const onError = (error: Error) => {
      const { code } = graphQLErrorDetails(error);
      setFailure(code === 'CONFLICT' ? 'limit' : code === 'BAD_USER_INPUT' ? 'invalid' : 'error');
    };
    if (keyword === null) {
      create({ variables: { input }, onCompleted, onError });
    } else {
      update({ variables: { id: keyword.id, input }, onCompleted, onError });
    }
  };

  return (
    <Modal
      opened
      onClose={onClose}
      title={keyword === null ? t('captionKeywords.create') : t('captionKeywords.editTitle')}
    >
      <form onSubmit={submit}>
        <Stack>
          <TextInput
            label={t('captionKeywords.text')}
            leftSection={<Captions size={16} aria-hidden />}
            value={text}
            maxLength={maxTextLength}
            required
            data-autofocus
            error={failure === 'invalid' ? t('captionKeywords.invalid') : undefined}
            styles={{ input: { fontFamily: regexp ? 'monospace' : undefined } }}
            onChange={(event) => {
              setText(event.currentTarget.value);
              setFailure(null);
            }}
          />
          <Group gap="sm">
            <Checkbox
              label={t('rules.regexp')}
              checked={regexp}
              onChange={(event) => {
                setRegexp(event.currentTarget.checked);
                setFailure(null);
              }}
            />
            <Checkbox
              label={t('rules.caseSensitive')}
              checked={caseSensitive}
              onChange={(event) => setCaseSensitive(event.currentTarget.checked)}
            />
          </Group>
          <ServiceMultiSelect
            label={t('captionKeywords.services')}
            description={t('captionKeywords.servicesDescription')}
            icon={<Tv size={16} aria-hidden />}
            services={withSelectedServices(
              services,
              keyword === null ? null : { services: keyword.services, excludeServices: [] },
            )}
            value={serviceIds}
            onChange={setServiceIds}
          />
          {rematched && <Alert color="amber">{t('captionKeywords.rematched')}</Alert>}
          {failure === 'limit' && (
            <Alert color="red" role="alert">
              {t('captionKeywords.limit', { count: maxCaptionKeywords })}
            </Alert>
          )}
          {failure === 'error' && (
            <Alert color="red" role="alert">
              {t('captionKeywords.saveError')}
            </Alert>
          )}
          <Group justify="flex-end">
            <Button variant="default" onClick={onClose}>
              {t('app.cancel')}
            </Button>
            <Button type="submit" loading={saving} disabled={text.trim() === ''}>
              {keyword === null ? t('captionKeywords.submit') : t('captionKeywords.save')}
            </Button>
          </Group>
        </Stack>
      </form>
    </Modal>
  );
}
