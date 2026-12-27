import { Button, Group, Modal, Stack, TextInput } from '@mantine/core';
import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';

type Props = {
  opened: boolean;
  // title は、行う操作の名前。
  title: string;
  // label は、入力欄の名前。
  label: string;
  submitLabel: string;
  // initialName は、開いたときに入れておく名前。
  initialName: string;
  maxLength?: number;
  saving: boolean;
  // validate は、使えない名前なら、その理由を返す。空の名前は、これがなくても送れない。
  validate?: (name: string) => string | null;
  onClose: () => void;
  // onSubmit は、前後の空白を除いた名前 name を保存する。入力欄に理由を出す失敗なら failed を呼ぶ。
  onSubmit: (name: string, failed: (message: string) => void) => void;
};

// NameDialog は、名前を 1 つ入れるダイアログ。名前を変えるときと、名前だけを決めて作るときに使う。
export function NameDialog({
  opened,
  title,
  label,
  submitLabel,
  initialName,
  maxLength,
  saving,
  validate,
  onClose,
  onSubmit,
}: Props) {
  const { t } = useTranslation();
  const [name, setName] = useState(initialName);
  const [error, setError] = useState<string | null>(null);
  // 開き直したら、今の名前から入れ直す。
  const [wasOpened, setWasOpened] = useState(opened);
  if (opened !== wasOpened) {
    setWasOpened(opened);
    if (opened) {
      setName(initialName);
      setError(null);
    }
  }
  const trimmed = name.trim();
  const problem = validate?.(trimmed) ?? null;
  const submittable = trimmed !== '' && problem === null && !saving;
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!submittable) {
      return;
    }
    setError(null);
    onSubmit(trimmed, setError);
  };

  return (
    <Modal opened={opened} onClose={onClose} title={title}>
      <form onSubmit={submit}>
        <Stack>
          <TextInput
            label={label}
            value={name}
            maxLength={maxLength}
            required
            data-autofocus
            error={problem ?? error}
            onChange={(event) => setName(event.currentTarget.value)}
          />
          <Group justify="flex-end">
            <Button variant="default" onClick={onClose}>
              {t('app.cancel')}
            </Button>
            <Button type="submit" loading={saving} disabled={trimmed === '' || problem !== null}>
              {submitLabel}
            </Button>
          </Group>
        </Stack>
      </form>
    </Modal>
  );
}
