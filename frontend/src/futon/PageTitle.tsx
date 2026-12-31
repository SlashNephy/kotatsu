import { Title, type TitleProps } from '@mantine/core';

type Props = Omit<TitleProps, 'order' | 'size'> & {
  // program は、番組名を題名にするとき。長い名前が多いので、ひと回り小さくする。
  program?: boolean;
};

// PageTitle は、画面の題名。1 つの画面に 1 つだけ置く。
export function PageTitle({ program = false, ...props }: Props) {
  return <Title {...props} order={2} size={program ? 'h3' : 'h2'} />;
}
