import {
  Button,
  Group,
  Modal,
  NumberInput,
  Select,
  Stack,
  Switch,
  Text,
  TextInput,
  type NumberInputProps,
  type SelectProps,
  type SwitchProps,
  type TextInputProps,
} from '@mantine/core';
import { useRef, useState, type ChangeEvent, type KeyboardEvent, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

import { InfoField, InfoSwitch } from '../futon';

// Parsed は、欄の入力を読んだ結果。読めなければ、欄の下に出す理由 error を持つ。
type Parsed<V> = { value: V; error?: undefined } | { error: string };

// useAutoSaveField は、数と文字の欄を、欄を離れたときか Enter で保存するための入力を持つ (#1740)。
// 打っている途中の値 (100 を打つ途中の 1 や 10) は保存しない。読めない値は、欄の下に理由を出して保存しない。
// 保存できなかったときは、打った値を残し、欄の下に保存できなかったことを出す (#2530)。もう一度欄を離れるか Enter を押せば、
// 保存し直す。保存の通知は、ほかの項目の保存で差し替わるので、欄の下の表示は、保存し直すか保存してある値に戻すまで残す。
// value は、保存してある値。保存してある値が変わったら (保存した、ほかの端末や管理者が変えた)、入力をそれに合わせる。
// ただし、打っている途中 (まだ保存しようとしていない) の欄は、打った値を残す (#2553)。保存しようとしたときに、保存してある値が
// 打ち始めたときから変わっていたら、保存せずにダイアログを出し、入力した値で保存するか、ほかで変わった値にするかを選ばせる。
// 食い違いは画面の側だけで見つけるので、確認してから送るまでの短い間にほかで変わった分は見逃す。
export function useAutoSaveField<V, D>({
  value,
  toDraft,
  parse,
  onSave,
  equals = Object.is,
}: {
  value: V;
  toDraft: (value: V) => D;
  parse: (draft: D) => Parsed<V>;
  onSave: (value: V) => Promise<boolean>;
  equals?: (a: V, b: V) => boolean;
}) {
  const { t } = useTranslation();
  const [draft, setDraft] = useState(() => toDraft(value));
  const [base, setBase] = useState(value);
  // showError は、保存しようとして読めなかったかどうか。打っている途中に理由を出さないよう、保存しようとするまでは出さない。
  const [showError, setShowError] = useState(false);
  // committed は、最後に保存に渡し、まだ保存してある値に届いていない値。
  // 保存して読み直すまでは、value はその前の値のままなので、保存するかどうかは value でなくこの値と比較する (#2336)。
  // Enter の後に欄を離れたとき (再認証の画面にフォーカスを取られたときを含む) に、同じ値を重ねて送らないためにも使う。
  // 保存できなかったら消し、送り直せるようにする。
  const [committed, setCommitted] = useState<{ value: V } | null>(null);
  // inFlight は、保存に渡し、まだ終わっていない保存の数。
  const [inFlight, setInFlight] = useState(0);
  // failed は、最後に送った保存ができなかったかどうか。保存し直すか、保存してある値に戻すまで残す (#2530)。
  const [failed, setFailed] = useState(false);
  // latest は、最後に保存に渡した値。保存の結果が、後から送った値のものかを見分ける。
  const latest = useRef<{ value: V } | null>(null);
  // editBase は、打ち始めたときの保存してある値 (送った値があればそれ)。打っていなければ null (#2553)。
  // 送った値を元に打ち始めたときは、その保存 sent と、送る前の保存してある値 fallback も控える。
  // 送った値を保存できなかったら、fallback を元に打ち始めたことにし、ほかで変わったと取り違えないようにする。
  const [editBase, setEditBase] = useState<{
    value: V;
    sent?: { value: V };
    fallback?: V;
  } | null>(null);
  // conflict は、保存しようとした値。打ち始めたときから保存してある値が変わっていて、どうするか選ぶ間だけ持つ (#2553)。
  const [conflict, setConflict] = useState<{ value: V } | null>(null);
  // 描画の中で、前に受け取った値と比較して入れ直す。effect で入れ直すと、古い入力で一度描いてしまう。
  if (!equals(value, base)) {
    setBase(value);
    // 保存が終わっていない間に届いた値は、前の保存を読み直したものなので、後から送った値の入力を上書きしない (#2336)。
    if (inFlight === 0) {
      if (committed !== null && equals(value, committed.value)) {
        // 送った値が届いた。入力は送った値か、その後に打った値なので、そのままにする。
        setCommitted(null);
      } else if (editBase !== null) {
        // 打っている途中なので、打った値を残す。保存しようとしたときに、ほかで変わったことを伝える (#2553)。
        setCommitted(null);
      } else {
        setDraft(toDraft(value));
        setShowError(false);
        setCommitted(null);
        setFailed(false);
      }
    }
  }
  const parsed = parse(draft);

  // send は、値を保存に渡す。
  const send = (next: V) => {
    const sent = { value: next };
    latest.current = sent;
    setEditBase(null);
    setCommitted(sent);
    setFailed(false);
    setInFlight((count) => count + 1);
    void onSave(next).then((ok) => {
      setInFlight((count) => count - 1);
      if (!ok) {
        // 後から別の値を送っていれば、そちらを残し、その結果を待つ。
        if (latest.current === sent) {
          setCommitted(null);
          setFailed(true);
          setEditBase((base) =>
            base !== null && base.sent === sent && base.fallback !== undefined
              ? { value: base.fallback }
              : base,
          );
        }
      }
    });
  };

  // edit は、打った値を入力に入れる。打ち始めたときは、そのときの保存してある値を控える (#2553)。
  const edit = (next: D) => {
    if (editBase === null) {
      setEditBase(
        committed !== null
          ? { value: committed.value, sent: committed, fallback: value }
          : { value },
      );
    }
    setDraft(next);
  };

  // commit は、入力 (next を渡したらそれ) を読み、保存してある値 (送った値があればそれ) と違えば保存する。
  const commit = (next: D = draft) => {
    if (next !== draft) {
      setDraft(next);
    }
    const result = parse(next);
    if (result.error !== undefined) {
      setShowError(true);

      return;
    }
    setShowError(false);
    // 読み直した形 (前後の空白を除いたものなど) を入力に出す。
    const normalized = toDraft(result.value);
    if (normalized !== next) {
      setDraft(normalized);
    }
    // 選ぶダイアログを出している間は、欄を離れても (ダイアログにフォーカスが移っても) 保存しない。
    if (conflict !== null) {
      return;
    }
    const saved = committed !== null ? committed.value : value;
    if (equals(result.value, saved)) {
      // 保存してある値に戻したら、保存できなかった値は残っていない。
      if (committed === null) {
        setFailed(false);
      }
      setEditBase(null);

      return;
    }
    // 打ち始めたときから、保存してある値がほかで変わっていた。打った値を変えていなければ、ほかで変わった値に合わせる。
    if (editBase !== null && committed === null && !equals(editBase.value, value)) {
      if (equals(result.value, editBase.value)) {
        setDraft(toDraft(value));
        setEditBase(null);
        setFailed(false);
      } else {
        setConflict({ value: result.value });
      }

      return;
    }
    send(result.value);
  };

  // resolve は、ダイアログで選んだとおりにする (#2553)。
  const resolve = (choice: 'mine' | 'theirs' | 'continue') => {
    if (conflict === null) {
      return;
    }
    setConflict(null);
    if (choice === 'mine') {
      send(conflict.value);
    } else if (choice === 'theirs') {
      setDraft(toDraft(value));
      setEditBase(null);
      setFailed(false);
    } else {
      // 編集を続ける。ほかで変わった値を見たので、次に保存するときは、今の保存してある値と比較する。
      setEditBase({ value });
    }
  };

  return {
    draft,
    setDraft: edit,
    commit,
    conflictModal: (
      <AutoSaveConflictModal
        opened={conflict !== null}
        theirs={String(toDraft(value))}
        mine={conflict !== null ? String(toDraft(conflict.value)) : ''}
        onResolve={resolve}
      />
    ),
    // 読めない理由を先に出す。読める値なら、保存できなかったことを出す。
    error:
      showError && parsed.error !== undefined
        ? parsed.error
        : failed
          ? t('settings.autosave.failed')
          : undefined,
    // onKeyDown は、Enter で保存する。かな漢字変換の確定の Enter では保存しない。
    onKeyDown: (event: KeyboardEvent<HTMLInputElement>) => {
      if (event.key === 'Enter' && !event.nativeEvent.isComposing) {
        commit();
      }
    },
  };
}

// AutoSaveConflictModal は、打っている途中に保存してある値がほかで変わったとき、どちらにするかを選ばせる (#2553)。
// 閉じたときは、編集を続ける。
function AutoSaveConflictModal({
  opened,
  theirs,
  mine,
  onResolve,
}: {
  opened: boolean;
  theirs: string;
  mine: string;
  onResolve: (choice: 'mine' | 'theirs' | 'continue') => void;
}): ReactNode {
  const { t } = useTranslation();
  const shown = (text: string) => (text === '' ? t('settings.autosave.conflictEmpty') : text);

  return (
    <Modal
      opened={opened}
      onClose={() => onResolve('continue')}
      title={t('settings.autosave.conflictTitle')}
    >
      <Stack gap="sm">
        <Text size="sm">{t('settings.autosave.conflictMessage')}</Text>
        <Stack gap={4}>
          <Text size="sm">
            {t('settings.autosave.conflictTheirs')}:{' '}
            <Text span fw={700}>
              {shown(theirs)}
            </Text>
          </Text>
          <Text size="sm">
            {t('settings.autosave.conflictMine')}:{' '}
            <Text span fw={700}>
              {shown(mine)}
            </Text>
          </Text>
        </Stack>
        <Group justify="flex-end" gap="xs">
          <Button variant="default" onClick={() => onResolve('continue')}>
            {t('settings.autosave.conflictContinue')}
          </Button>
          <Button variant="default" onClick={() => onResolve('theirs')}>
            {t('settings.autosave.conflictTheirsButton')}
          </Button>
          <Button onClick={() => onResolve('mine')}>
            {t('settings.autosave.conflictMineButton')}
          </Button>
        </Group>
      </Stack>
    </Modal>
  );
}

type NumberRange = {
  min: number | undefined;
  max: number | undefined;
  integer: boolean;
};

// numberProblem は、数の欄の値が保存できないなら、何が誤りかを返す。保存できるなら null を返す。
function numberProblem(draft: number | string, { min, max, integer }: NumberRange) {
  if (typeof draft !== 'number' || !Number.isFinite(draft)) {
    return 'notNumber';
  }
  if (integer && !Number.isInteger(draft)) {
    return 'notInteger';
  }
  if (min !== undefined && draft < min) {
    return 'tooSmall';
  }

  return max !== undefined && draft > max ? 'tooLarge' : null;
}

// useNumberError は、数の欄の値が保存できないなら、何が誤りかと直し方を書いた文を返す関数を返す。保存できるなら null を返す。
export function useNumberError() {
  const { t } = useTranslation();
  const fix = ({ min, max, integer }: NumberRange) => {
    const kind = integer ? 'integer' : 'number';
    if (min !== undefined && max !== undefined) {
      return t(`settings.autosave.${kind}Range`, { min, max });
    }
    if (min !== undefined) {
      return t(`settings.autosave.${kind}Min`, { min });
    }
    if (max !== undefined) {
      return t(`settings.autosave.${kind}Max`, { max });
    }

    return t(`settings.autosave.${kind}`);
  };

  return (draft: number | string, range: NumberRange) => {
    const problem = numberProblem(draft, range);

    return problem === null
      ? null
      : t('settings.autosave.invalid', {
          problem: t(`settings.autosave.${problem}`),
          fix: fix(range),
        });
  };
}

// InfoLabelProps は、欄の名前。info を渡すと、名前の横の info のアイコンを押したときに説明を出す。
type InfoLabelProps =
  | { label?: ReactNode; info?: undefined }
  | {
      label: string;
      info: Exclude<ReactNode, null | undefined | boolean>;
      description?: undefined;
    };

type AutoSaveNumberInputProps = Omit<
  NumberInputProps,
  | 'label'
  | 'value'
  | 'defaultValue'
  | 'onChange'
  | 'onBlur'
  | 'onKeyDown'
  | 'error'
  | 'clampBehavior'
> & {
  // validate は、範囲のほかに確認することがあれば、理由を返す。
  validate?: (value: number) => string | null;
} & InfoLabelProps &
  (
    | {
        // nullable は、空の欄を、値がない (null) として保存してよいかどうか。
        nullable?: false;
        // value は、保存してある値。
        value: number;
        onSave: (value: number) => Promise<boolean>;
      }
    | {
        nullable: true;
        // value は、保存してある値。null は空の欄で表す。
        value: number | null;
        onSave: (value: number | null) => Promise<boolean>;
      }
  );

// AutoSaveNumberInput は、欄を離れたときか Enter で保存する数の欄 (#1740)。min、max、allowDecimal から外れた値は、
// 理由を出して保存しない。Mantine は、欄を離れたときに範囲へ丸めるので、丸めずに理由を出すよう、丸めを切る。
export function AutoSaveNumberInput(allProps: AutoSaveNumberInputProps) {
  // onSave は、nullable で絞り込んでから呼ぶので、allProps から使う。props には渡さない。
  const {
    value,
    nullable,
    validate,
    min,
    max,
    allowDecimal = true,
    onSave: _onSave,
    label,
    info,
    ...props
  } = allProps;
  const { t } = useTranslation();
  const numberError = useNumberError();
  const field = useAutoSaveField<number | null, number | string>({
    value,
    toDraft: (saved) => saved ?? '',
    parse: (draft) => {
      if (draft === '') {
        return nullable === true ? { value: null } : { error: t('settings.autosave.required') };
      }
      const number = typeof draft === 'number' ? draft : Number.NaN;
      const invalid =
        numberError(number, { min, max, integer: allowDecimal === false }) ??
        validate?.(number) ??
        null;

      return invalid === null ? { value: number } : { error: invalid };
    },
    // 空の欄を null として読むのは nullable のときだけなので、そうでなければ null は届かない。
    onSave: (next) =>
      allProps.nullable === true
        ? allProps.onSave(next)
        : next === null
          ? Promise.resolve(false)
          : allProps.onSave(next),
  });

  const input = {
    ...props,
    min,
    max,
    allowDecimal,
    clampBehavior: 'none',
    value: field.draft,
    onChange: field.setDraft,
    onBlur: () => field.commit(),
    onKeyDown: field.onKeyDown,
    error: field.error,
  } as const;

  return (
    <>
      {allProps.info === undefined ? (
        <NumberInput {...input} label={label} />
      ) : (
        <InfoField name={allProps.label} info={info} size={props.size}>
          {(id) => <NumberInput {...input} id={id} />}
        </InfoField>
      )}
      {field.conflictModal}
    </>
  );
}

type AutoSaveTextInputProps = Omit<
  TextInputProps,
  'label' | 'value' | 'defaultValue' | 'onChange' | 'onBlur' | 'onKeyDown' | 'error'
> & {
  value: string;
  onSave: (value: string) => Promise<boolean>;
  // required は、空の欄を保存させないかどうか。
  required?: boolean;
  // validate は、ほかに確認することがあれば、理由を返す。
  validate?: (value: string) => string | null;
  // trim は、前後の空白を除いて保存するかどうか。
  trim?: boolean;
  // normalize は、確認した値を、保存する形 (郵便番号の数字だけなど) にする。保存してある値とは、この形で比較する。
  normalize?: (value: string) => string;
} & InfoLabelProps;

// AutoSaveTextInput は、欄を離れたときか Enter で保存する文字の欄 (#1740)。
export function AutoSaveTextInput(allProps: AutoSaveTextInputProps) {
  const {
    value,
    onSave,
    required = false,
    validate,
    trim = true,
    normalize = (text) => text,
    label,
    info,
    ...props
  } = allProps;
  const { t } = useTranslation();
  const field = useAutoSaveField<string, string>({
    value,
    toDraft: (saved) => saved,
    parse: (draft) => {
      const text = trim ? draft.trim() : draft;
      if (required && text === '') {
        return { error: t('settings.autosave.required') };
      }
      const invalid = validate?.(text) ?? null;

      return invalid === null ? { value: normalize(text) } : { error: invalid };
    },
    onSave,
  });

  const input = {
    ...props,
    value: field.draft,
    onChange: (event: ChangeEvent<HTMLInputElement>) => field.setDraft(event.currentTarget.value),
    onBlur: () => field.commit(),
    onKeyDown: field.onKeyDown,
    error: field.error,
  };

  return (
    <>
      {allProps.info === undefined ? (
        <TextInput {...input} label={label} />
      ) : (
        <InfoField name={allProps.label} info={info} size={props.size}>
          {(id) => <TextInput {...input} id={id} />}
        </InfoField>
      )}
      {field.conflictModal}
    </>
  );
}

// useAutoSavedValue は、切り替えと選ぶ項目を、変えたらすぐ保存するための値を持つ (#1740)。
// 変えた値は、保存して読み直した値が届くまで出す。保存できなかったら、変える前の値 (保存してある値) に戻す。
// 保存してある値が変わったら (保存した、ほかの端末や管理者が変えた)、変えた値を破棄して、保存してある値を出す。
// ただし、続けて変えたときに、前の保存を読み直した値が届いても、後から変えた値を残す。破棄すると、一覧をまるごと
// 置き換える項目では、次に変えたときに、画面に出ている古い一覧から値を作り、後から変えた分を元に戻してしまう。
export function useAutoSavedValue<V>(
  saved: V,
  onSave: (value: V) => Promise<boolean>,
  equals: (a: V, b: V) => boolean = Object.is,
): [V, (value: V) => void] {
  // pending は、最後に保存に渡した値 sent と、いま届いている保存してある値 base。
  const [pending, setPending] = useState<{ sent: { value: V }; base: V } | null>(null);
  // inFlight は、保存に渡し、まだ終わっていない保存の数。
  const [inFlight, setInFlight] = useState(0);
  // history は、続けて保存に渡した値。届いた値が、自分の保存を読み直したものかを見分ける。
  const [history, setHistory] = useState<readonly V[]>([]);
  if (pending !== null) {
    if (inFlight === 0 && equals(pending.sent.value, saved)) {
      // 最後に送った値が届いた。この後に届く値は、ほかで変わった値として出す。
      setPending(null);
    } else if (!equals(pending.base, saved)) {
      const mine = history.some((value) => equals(value, saved));
      setPending(mine ? { ...pending, base: saved } : null);
    }
  }
  const current = pending !== null ? pending.sent.value : saved;

  const change = (value: V) => {
    const sent = { value };
    // 保存が終わっていても、最後に送った値が届くまで (pending が残っている間) は、前の保存を読み直した値が届きうる。
    setHistory(inFlight > 0 || pending !== null ? [...history, value] : [value]);
    setPending({ sent, base: saved });
    setInFlight((count) => count + 1);
    void onSave(value).then((ok) => {
      setInFlight((count) => count - 1);
      if (!ok) {
        // 後から別の値に変えていれば、そちらを残す。
        setPending((p) => (p?.sent === sent ? null : p));
      }
    });
  };

  return [current, change];
}

type AutoSaveSwitchProps = Omit<
  SwitchProps,
  'label' | 'checked' | 'defaultChecked' | 'onChange'
> & {
  // checked は、保存してある値。
  checked: boolean;
  onSave: (checked: boolean) => Promise<boolean>;
} & InfoLabelProps;

// AutoSaveSwitch は、切り替えたらすぐ保存する切り替え (#1740)。保存できなかったら、切り替える前に戻す。
export function AutoSaveSwitch(allProps: AutoSaveSwitchProps) {
  const { checked, onSave, label, info, ...props } = allProps;
  const [current, change] = useAutoSavedValue(checked, onSave);
  const input = {
    ...props,
    checked: current,
    onChange: (event: ChangeEvent<HTMLInputElement>) => change(event.currentTarget.checked),
  };

  return allProps.info === undefined ? (
    <Switch {...input} label={label} />
  ) : (
    <InfoSwitch {...input} name={allProps.label} info={info} />
  );
}

type AutoSaveSelectProps = Omit<
  SelectProps,
  'label' | 'value' | 'defaultValue' | 'onChange' | 'allowDeselect'
> & {
  // value は、保存してある値。
  value: string;
  onSave: (value: string) => Promise<boolean>;
} & InfoLabelProps;

// AutoSaveSelect は、選んだらすぐ保存する選ぶ項目 (#1740)。保存できなかったら、選ぶ前に戻す。選んだ項目は外せない。
export function AutoSaveSelect(allProps: AutoSaveSelectProps) {
  const { value, onSave, label, info, ...props } = allProps;
  const [current, change] = useAutoSavedValue(value, onSave);
  const input = {
    ...props,
    allowDeselect: false,
    value: current,
    onChange: (next: string | null) => {
      if (next !== null && next !== current) {
        change(next);
      }
    },
  };

  return allProps.info === undefined ? (
    <Select {...input} label={label} />
  ) : (
    <InfoField name={allProps.label} info={info} size={props.size}>
      {(id) => <Select {...input} id={id} />}
    </InfoField>
  );
}
