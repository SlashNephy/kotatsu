import {
  Alert,
  Button,
  Group,
  Modal,
  MultiSelect,
  NumberInput,
  Stack,
  Switch,
  Text,
  TextInput,
} from '@mantine/core';
import { Save, Trash2 } from 'lucide-react';
import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';

import type { GuideViewEditorCreateMutation } from './__generated__/GuideViewEditorCreateMutation.graphql';
import type { GuideViewEditorDeleteMutation } from './__generated__/GuideViewEditorDeleteMutation.graphql';
import type { GuideViewEditorUpdateMutation } from './__generated__/GuideViewEditorUpdateMutation.graphql';
import { GenreMultiSelect } from './GenreMultiSelect';
import { decodeGenre, encodeGenre, type Genre } from './guideView';
import { renderServiceOption, serviceGroups } from './serviceOption';

// EditableGuideView は、編集する番組表ビュー。id がなければ、新しく作る。
export type EditableGuideView = {
  id: string | undefined;
  name: string;
  genres: readonly Genre[];
  excludeGenres: readonly Genre[];
  minDurationSeconds: number | null | undefined;
  services: readonly string[];
  hideEmptyServices: boolean;
  freeOnly: boolean;
};

type Props = {
  view: EditableGuideView;
  // services は、並びに選べるサービス。
  services: readonly {
    id: string;
    name: string;
    logoUrl: string | null | undefined;
    serviceId: number;
    channelType: { displayName: string };
  }[];
  onClose: () => void;
  // onSaved は、保存したビューの ID を受け取る。消したときは undefined を受け取る。
  onSaved: (id: string | undefined) => void;
};

// GuideViewEditor は、番組表ビューを作り、変え、消すダイアログ。
export function GuideViewEditor({ view, services, onClose, onSaved }: Props) {
  const { t } = useTranslation();
  const [name, setName] = useState(view.name);
  const [genres, setGenres] = useState(view.genres.map(encodeGenre));
  const [excludeGenres, setExcludeGenres] = useState(view.excludeGenres.map(encodeGenre));
  // 最短の長さは秒で持ち、画面では分で見せる。入力を変えていなければ、秒の値をそのまま送る。
  const [minSeconds, setMinSeconds] = useState(view.minDurationSeconds ?? null);
  const [serviceOrder, setServiceOrder] = useState([...view.services]);
  const [hideEmpty, setHideEmpty] = useState(view.hideEmptyServices);
  const [freeOnly, setFreeOnly] = useState(view.freeOnly);
  const [error, setError] = useState<string | null>(null);
  // 入力を変えたまま閉じようとしたら、破棄してよいかの確認を出す (#2531)。変えていなければ、すぐ閉じる。
  const dirty =
    name !== view.name ||
    JSON.stringify(genres) !== JSON.stringify(view.genres.map(encodeGenre)) ||
    JSON.stringify(excludeGenres) !== JSON.stringify(view.excludeGenres.map(encodeGenre)) ||
    minSeconds !== (view.minDurationSeconds ?? null) ||
    JSON.stringify(serviceOrder) !== JSON.stringify(view.services) ||
    hideEmpty !== view.hideEmptyServices ||
    freeOnly !== view.freeOnly;
  const [confirmingClose, setConfirmingClose] = useState(false);
  const close = () => {
    if (!dirty) {
      onClose();

      return;
    }
    // Escape で閉じようとしたときは、同じキーの押下が開いた確認にも届き、すぐ閉じてしまう。押下の処理を終えてから開く。
    setTimeout(() => setConfirmingClose(true), 0);
  };
  // 作成と更新の応答で、ビューの全項目を返し、Relay のストアを新しくする。番組表を再取得する前に編集を開いても、保存した値で開く (#614)。
  const [create, creating] = useMutation<GuideViewEditorCreateMutation>(graphql`
    mutation GuideViewEditorCreateMutation($input: GuideViewInput!) {
      createGuideView(input: $input) {
        id
        name
        genres {
          lv1
          lv2
        }
        excludeGenres {
          lv1
          lv2
        }
        minDurationSeconds
        services {
          id
        }
        hideEmptyServices
        freeOnly
      }
    }
  `);
  const [update, updating] = useMutation<GuideViewEditorUpdateMutation>(graphql`
    mutation GuideViewEditorUpdateMutation($id: ID!, $input: GuideViewInput!) {
      updateGuideView(id: $id, input: $input) {
        id
        name
        genres {
          lv1
          lv2
        }
        excludeGenres {
          lv1
          lv2
        }
        minDurationSeconds
        services {
          id
        }
        hideEmptyServices
        freeOnly
      }
    }
  `);
  const [remove, removing] = useMutation<GuideViewEditorDeleteMutation>(graphql`
    mutation GuideViewEditorDeleteMutation($id: ID!) {
      deleteGuideView(id: $id)
    }
  `);

  // 名前のない中分類の条件 (API で作ったビューにあるものなど) は、消すまで選択肢に残す。
  const keep = [...view.genres, ...view.excludeGenres];

  const submit = (event: FormEvent) => {
    event.preventDefault();
    // 空白だけの名前は、Enter で送られても保存しない。
    if (name.trim() === '') {
      return;
    }
    setError(null);
    const input = {
      name: name.trim(),
      genres: genres.map(decodeGenre),
      excludeGenres: excludeGenres.map(decodeGenre),
      minDurationSeconds: minSeconds,
      services: serviceOrder,
      hideEmptyServices: hideEmpty,
      freeOnly,
    };
    const onError = () => setError(t('guide.view.saveError'));
    if (view.id === undefined) {
      create({
        variables: { input },
        onCompleted: (response) => onSaved(response.createGuideView.id),
        onError,
      });
    } else {
      const id = view.id;
      update({ variables: { id, input }, onCompleted: () => onSaved(id), onError });
    }
  };

  // 削除は、確認してから消す。ビューは局の順番や条件を組み合わせた設定で、消すと組み直す手間がかかる (#2567)。
  const [confirmingDelete, setConfirmingDelete] = useState(false);
  const deleteView = () => {
    if (view.id === undefined) {
      return;
    }
    remove({
      variables: { id: view.id },
      onCompleted: () => onSaved(undefined),
      onError: () => {
        setConfirmingDelete(false);
        setError(t('guide.view.deleteError'));
      },
    });
  };

  return (
    <Modal
      opened
      onClose={close}
      // 削除の確認や、閉じてよいかの確認を開いている間は、Escape で確認だけを閉じ、編集は開いたままにする。
      closeOnEscape={!confirmingDelete && !confirmingClose}
      title={view.id === undefined ? t('guide.view.createTitle') : t('guide.view.editTitle')}
    >
      <form onSubmit={submit}>
        <Stack>
          {view.id === undefined && (
            <Text size="sm" c="dimmed">
              {t('guide.view.createHint')}
            </Text>
          )}
          <TextInput
            label={t('guide.view.name')}
            value={name}
            onChange={(e) => setName(e.currentTarget.value)}
            required
            maxLength={100}
          />
          <GenreMultiSelect
            label={t('guide.view.genres')}
            keep={keep}
            value={genres}
            onChange={setGenres}
          />
          <GenreMultiSelect
            label={t('guide.view.excludeGenres')}
            keep={keep}
            value={excludeGenres}
            onChange={setExcludeGenres}
          />
          <NumberInput
            label={t('guide.view.minDuration')}
            value={minSeconds == null ? '' : Math.round(minSeconds / 60)}
            onChange={(value) => setMinSeconds(typeof value === 'number' ? value * 60 : null)}
            min={1}
            max={24 * 60}
            allowDecimal={false}
            suffix={t('guide.view.minutes')}
          />
          <MultiSelect
            label={t('guide.view.services')}
            description={t('guide.view.servicesDescription')}
            data={serviceGroups(
              services,
              // 同じ名前のサービスが、別のチャンネル種別や、同じ放送局の別のサービスにもあるので、種別とサービス ID を添える。
              // 選んだ後の欄には種別が出ないので、まとめた放送波とは別に、名前にも添える。
              (service) =>
                `${service.name}（${service.channelType.displayName}・${service.serviceId}）`,
            )}
            renderOption={renderServiceOption(services)}
            value={serviceOrder}
            onChange={setServiceOrder}
            searchable
            clearable
          />
          <Switch
            label={t('guide.view.freeOnly')}
            checked={freeOnly}
            onChange={(e) => setFreeOnly(e.currentTarget.checked)}
          />
          <Switch
            label={t('guide.view.hideEmpty')}
            checked={hideEmpty}
            onChange={(e) => setHideEmpty(e.currentTarget.checked)}
          />
          {error !== null && (
            <Alert color="red" role="alert">
              {error}
            </Alert>
          )}
          <Group justify="space-between">
            {view.id !== undefined ? (
              <Button
                type="button"
                color="red"
                variant="subtle"
                leftSection={<Trash2 size={16} aria-hidden />}
                onClick={() => setConfirmingDelete(true)}
              >
                {t('guide.view.delete')}
              </Button>
            ) : (
              <span />
            )}
            <Button
              type="submit"
              loading={creating || updating}
              disabled={name.trim() === ''}
              // 隣に「削除」が並ぶ、編集のときだけアイコンを付ける。
              leftSection={view.id === undefined ? undefined : <Save size={16} aria-hidden />}
            >
              {t('guide.view.save')}
            </Button>
          </Group>
        </Stack>
      </form>
      <Modal
        opened={confirmingDelete}
        // 削除している間は閉じさせない。閉じると、消えていないように見えたまま編集を続けられる。
        onClose={() => {
          if (!removing) {
            setConfirmingDelete(false);
          }
        }}
        closeOnEscape={!removing}
        closeOnClickOutside={!removing}
        withCloseButton={!removing}
        title={t('guide.view.deleteTitle')}
      >
        <Stack>
          <Text size="sm">{t('guide.view.deleteConfirm', { name: view.name })}</Text>
          <Group justify="flex-end">
            <Button
              variant="default"
              disabled={removing}
              onClick={() => setConfirmingDelete(false)}
            >
              {t('guide.view.deleteCancel')}
            </Button>
            <Button color="red" loading={removing} onClick={deleteView}>
              {t('guide.view.delete')}
            </Button>
          </Group>
        </Stack>
      </Modal>
      <Modal
        opened={confirmingClose}
        onClose={() => setConfirmingClose(false)}
        title={t('guide.view.discardTitle')}
      >
        <Stack>
          <Text size="sm">{t('guide.view.discardDescription')}</Text>
          <Group justify="flex-end">
            <Button variant="default" onClick={() => setConfirmingClose(false)}>
              {t('guide.view.discardStay')}
            </Button>
            <Button color="red" onClick={onClose}>
              {t('guide.view.discard')}
            </Button>
          </Group>
        </Stack>
      </Modal>
    </Modal>
  );
}
