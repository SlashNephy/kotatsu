import { Alert, Button, type ButtonProps, Code, Group, Stack, Text } from '@mantine/core';
import { useClipboard } from '@mantine/hooks';
import { Check, Copy } from 'lucide-react';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

type Props = {
  // value は、クリップボードに入れる文字列。
  value: string;
  copyLabel: string;
  copiedLabel: string;
  // icon は、ボタンの先頭にアイコンを付けるかどうか。
  icon?: boolean;
  button?: ButtonProps;
  // showValueOnFailure は、コピーできなかったときに、値も出すかどうか。値のすべてを画面に出していない所で使う。
  showValueOnFailure?: boolean;
  // children は、ボタンの左に並べる、コピーする値の表示。
  children?: ReactNode;
};

// CopyField は、値をコピーするボタン。コピーできなければ、値の下に失敗を示す。HTTP で開いていてクリップボードがないときや、
// ブラウザに拒否されたときに、コピーできたと思い込ませないためである。
export function CopyField(props: Props) {
  // 値が変わったら、前の値の結果を残さない。
  return <Field key={props.value} {...props} />;
}

function Field({
  value,
  copyLabel,
  copiedLabel,
  icon = false,
  button,
  showValueOnFailure = false,
  children,
}: Props) {
  const { t } = useTranslation();
  const clipboard = useClipboard({ timeout: 1000 });
  const Icon = clipboard.copied ? Check : Copy;
  const iconSize = String(button?.size).startsWith('compact-') ? 12 : 14;
  const copyButton = (
    <Button
      variant="default"
      leftSection={icon && <Icon size={iconSize} aria-hidden />}
      {...button}
      onClick={() => clipboard.copy(value)}
    >
      {clipboard.copied ? copiedLabel : copyLabel}
    </Button>
  );

  return (
    <Stack gap={4}>
      {children === undefined ? (
        copyButton
      ) : (
        <Group gap="xs" wrap="nowrap">
          {children}
          {copyButton}
        </Group>
      )}
      {clipboard.error !== null && (
        <Alert color="red" role="alert" p="xs">
          <Text size="sm">{t('clipboard.failed')}</Text>
          {showValueOnFailure && (
            <Code block mt="xs">
              {value}
            </Code>
          )}
        </Alert>
      )}
    </Stack>
  );
}
