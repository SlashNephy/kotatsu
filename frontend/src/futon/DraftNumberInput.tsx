import { NumberInput, type NumberInputProps } from '@mantine/core';
import { useRef, useState } from 'react';

type Props = Omit<NumberInputProps, 'value' | 'defaultValue' | 'onChange' | 'onBlur' | 'ref'> & {
  // value は、今の値。値がなければ null で、欄を空にする。
  value: number | null;
  // onChange は、数として読める値を入力するたびに呼ぶ。欄を空にしたら null を渡す。
  // 1 文字ずつ消すと、空になる前に残りの数字でも呼ぶので、null を無視すると、消し残しの値になる。
  onChange: (value: number | null) => void;
};

// DraftNumberInput は、入力の途中の文字を保つ数値の入力欄。
// NumberInput に今の値をそのまま渡すと、空の欄や「-」だけの欄を既定値や丸めた値に置き換えたときに、
// 入力している文字まで書き換わり、続けて打った数字がつながって別の値になる。
// そのため、フォーカスがある間は打った文字を出し、離れたら今の値に戻す。
export function DraftNumberInput({ value, onChange, ...props }: Props) {
  const [draft, setDraft] = useState<number | string | null>(null);
  const input = useRef<HTMLInputElement>(null);

  return (
    <NumberInput
      {...props}
      ref={input}
      value={draft ?? value ?? ''}
      onChange={(next) => {
        // 範囲に収めた値は、離れるときに届くので、今の値をそのまま出す。
        // NumberInput の onFocus は遅れて届くので、フォーカスは要素で確認する。
        if (input.current !== null && document.activeElement === input.current) {
          setDraft(next);
        }
        // 「1.」のような小数の途中は文字で届くので、数として読む。「-」だけのように読めなければ、続きを待つ。
        const parsed = next === '' ? null : Number(next);
        if (parsed === null || Math.abs(parsed) <= Number.MAX_SAFE_INTEGER) {
          onChange(parsed);
        }
      }}
      onBlur={() => setDraft(null)}
    />
  );
}
