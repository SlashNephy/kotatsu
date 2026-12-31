import { Box, Group, Input, Switch, type InputLabelProps, type SwitchProps } from '@mantine/core';
import { useId, type ReactNode } from 'react';

import { InfoPopover } from './InfoPopover';

type LabelProps = {
  // name は、欄の名前。
  name: string;
  // mark は、名前の横に付けるアイコン (端末間で同期する設定のアイコンなど)。
  mark?: ReactNode;
  // info は、info のアイコンを押したときに出す説明。
  info: ReactNode;
};

type InfoFieldProps = LabelProps & {
  size?: InputLabelProps['size'];
  // children は、受け取った ID を付けた入力欄を返す。欄の名前を、この ID の入力欄に結びつける。
  children: (id: string) => ReactNode;
};

// InfoField は、名前の横の info のアイコンを押すと説明を出す入力欄。
// アイコンは label 要素の外に置く。中に置くと、入力欄の読み上げの名前に、アイコンの名前が混ざる。
export function InfoField({ name, mark, info, size, children }: InfoFieldProps) {
  const id = useId();

  return (
    <Box>
      <Group gap={4} wrap="nowrap">
        <Input.Label htmlFor={id} size={size}>
          <LabelText name={name} mark={mark} />
        </Input.Label>
        <InfoPopover name={name}>{info}</InfoPopover>
      </Group>
      {children(id)}
    </Box>
  );
}

// InfoSwitch は、名前の横の info のアイコンを押すと説明を出すスイッチ。
export function InfoSwitch({
  name,
  mark,
  info,
  ...props
}: LabelProps & Omit<SwitchProps, 'name' | 'label' | 'description'>) {
  return (
    <Group gap={4} wrap="nowrap">
      <Switch {...props} label={<LabelText name={name} mark={mark} />} />
      <InfoPopover name={name}>{info}</InfoPopover>
    </Group>
  );
}

function LabelText({ name, mark }: Pick<LabelProps, 'name' | 'mark'>) {
  return (
    <Group gap={6} component="span">
      {name}
      {mark}
    </Group>
  );
}
