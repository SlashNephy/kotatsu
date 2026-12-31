import { Title, type TitleProps } from '@mantine/core';

// SectionTitle は、画面の中をカードより大きく分ける見出し。画面の題名 (PageTitle) より小さく、カードの見出し (CardTitle) より大きくする。
export function SectionTitle(props: Omit<TitleProps, 'order' | 'size'>) {
  return <Title {...props} order={3} size="h4" />;
}
