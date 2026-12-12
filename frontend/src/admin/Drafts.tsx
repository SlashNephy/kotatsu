import { Button, Group } from '@mantine/core';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';

import { useNumberRangeMessage } from '../settings/AutoSaveFields';

// maxSortOrder は、並び順の上限。サーバーの上限と同じ。
const maxSortOrder = 10000;

// Draft は、欄に打った値。数の欄は数か空の文字列、文字の欄は文字列。
type Draft = number | string;

// Parse は、欄に打った値を、保存する値にする。保存できない値なら、理由を返す。
type Parse<V> = (draft: Draft) => { value: V } | { error: string };

// DraftChange は、保存する値。
export type DraftChange<V> = { id: string; value: V };

// useDrafts は、欄に打った、まだ保存していない値を、行の ID ごとに持つ。
// 並び順のように、保存すると一覧がすぐ並び替わる欄は、自動では保存せず、保存のボタンでまとめて保存する。
export function useDrafts<V>(parse: Parse<V>) {
  const [drafts, setDrafts] = useState<Record<string, Draft>>({});

  // field は、id の行の欄に渡す値と、変えたときの処理を返す。saved は、保存してある値を欄に出す形にしたもの。
  const field = (id: string, saved: Draft) => {
    const draft = drafts[id];
    const parsed = draft === undefined ? null : parse(draft);

    return {
      value: draft ?? saved,
      error: parsed !== null && 'error' in parsed ? parsed.error : undefined,
      onChange: (value: Draft) => setDrafts((current) => ({ ...current, [id]: value })),
    };
  };

  // changes は、保存してある値 saved と違う、正しい値の欄を返す。
  const changes = (saved: (id: string) => V): DraftChange<V>[] =>
    Object.entries(drafts).flatMap(([id, draft]) => {
      const parsed = parse(draft);

      return 'value' in parsed && parsed.value !== saved(id) ? [{ id, value: parsed.value }] : [];
    });

  return {
    field,
    changes,
    // invalid は、正しくない値の欄があるかどうか。あれば保存しない。
    invalid: Object.values(drafts).some((draft) => 'error' in parse(draft)),
    // discard は、保存した changes の下書きを破棄する。保存の途中で打ち直した欄は、打ち直した値を残す。
    discard: (saved: DraftChange<V>[]) =>
      setDrafts((current) => {
        const next = { ...current };
        for (const change of saved) {
          const draft = next[change.id];
          const parsed = draft === undefined ? null : parse(draft);
          if (parsed !== null && 'value' in parsed && parsed.value === change.value) {
            delete next[change.id];
          }
        }

        return next;
      }),
  };
}

// useSortOrderParse は、並び順の欄の値を読む関数を返す。nullable なら、空の欄を「並び順の上書きを消す」(null) として読む。
export function useSortOrderParse(nullable: boolean): Parse<number | null> {
  const { t } = useTranslation();
  const rangeMessage = useNumberRangeMessage();

  return (draft) => {
    if (draft === '') {
      return nullable ? { value: null } : { error: t('settings.autosave.required') };
    }
    if (
      typeof draft !== 'number' ||
      !Number.isInteger(draft) ||
      draft < 0 ||
      draft > maxSortOrder
    ) {
      return { error: rangeMessage({ min: 0, max: maxSortOrder, integer: true }) };
    }

    return { value: draft };
  };
}

// useRequiredTextParse は、空にできない文字の欄の値を、前後の空白を除いて読む関数を返す。
export function useRequiredTextParse(): Parse<string> {
  const { t } = useTranslation();

  return (draft) => {
    const text = String(draft).trim();

    return text === '' ? { error: t('settings.autosave.required') } : { value: text };
  };
}

// SaveButton は、打った値をまとめて保存するボタン。
// 1 つの画面に幾つも置くので、保存する対象の名前 label を付けて見分けさせる。
export function SaveButton({
  label,
  disabled,
  onSave,
}: {
  label: string;
  disabled: boolean;
  onSave: () => void;
}) {
  const { t } = useTranslation();

  return (
    <Group role="group" aria-label={label} justify="flex-end">
      <Button size="compact-sm" disabled={disabled} onClick={onSave}>
        {t('admin.save')}
      </Button>
    </Group>
  );
}
