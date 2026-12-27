import { Group, List, Progress, Stack, Text } from '@mantine/core';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';

import type { Strength } from '../password/zxcvbn';

// minScore は、サーバーの password.MinScore と同じ閾値。これ未満は、サーバーが拒否する。
const minScore = 2;

const colors = ['red', 'red', 'amber', 'mikan', 'teal'] as const;
const labels = [
  'password.strength.score0',
  'password.strength.score1',
  'password.strength.score2',
  'password.strength.score3',
  'password.strength.score4',
] as const;

type Checked = {
  password: string;
  inputs: string;
  strength: Strength;
};

export type PasswordStrengthState = {
  // strength は、画面に出す判定。入力の途中は、判定し終えるまで前のパスワードの判定を出す。
  strength: Strength | null;
  // acceptable は、今のパスワードを判定し終え、サーバーが受け付ける強度だと分かったときに true。
  // 判定し終えるまでと、空のパスワードは false。判定の辞書を読み込めなかったら、空でなければ true にして、サーバーに任せる。
  acceptable: boolean;
};

// usePasswordStrength は、入力中のパスワードの強度を、zxcvbn-ts (日本語の辞書入り) で判定する (設計書 2.2)。
// 判定は入力中のフィードバックで、拒否するかどうかはサーバーが決める。辞書は大きいので、使うときに読み込む。
// userInputs は、ユーザー名のように、パスワードに使われると推測しやすい語。
export function usePasswordStrength(password: string, userInputs: string[]): PasswordStrengthState {
  const [checked, setChecked] = useState<Checked | null>(null);
  // loadFailed は、判定の辞書を読み込めなかったかどうか。読み込めなければ、送るのを止めず、サーバーに判定を任せる。
  const [loadFailed, setLoadFailed] = useState(false);
  const inputs = userInputs.join('\n');

  // 消したら、描く間に前の判定を破棄する (#2626)。
  if (password === '' && checked !== null) {
    setChecked(null);
  }
  useEffect(() => {
    if (password === '') {
      return;
    }
    let canceled = false;
    void import('../password/zxcvbn').then(
      ({ checkStrength }) => {
        if (!canceled) {
          setChecked({
            password,
            inputs,
            strength: checkStrength(
              password,
              inputs.split('\n').filter((input) => input !== ''),
            ),
          });
        }
      },
      () => {
        if (!canceled) {
          setLoadFailed(true);
        }
      },
    );

    return () => {
      canceled = true;
    };
  }, [password, inputs]);

  if (password === '') {
    return { strength: null, acceptable: false };
  }
  if (checked === null) {
    return { strength: null, acceptable: loadFailed };
  }
  const current = checked.password === password && checked.inputs === inputs;
  return {
    strength: checked.strength,
    acceptable: current ? checked.strength.score >= minScore : loadFailed,
  };
}

type Props = {
  strength: Strength | null;
};

// PasswordStrength は、usePasswordStrength の判定を出す。
export function PasswordStrength({ strength }: Props) {
  const { t } = useTranslation();

  // 打ち始めたときに下の欄が動かないよう、判定がない間も、見出しと目盛りの場所を取る。
  if (strength === null) {
    return (
      <Stack gap={4} aria-hidden>
        <Text size="sm" c="dimmed">
          {t('password.strength.label')}
        </Text>
        <Progress value={0} />
      </Stack>
    );
  }
  const score = Math.max(0, Math.min(4, strength.score));
  const label = labels[score] ?? labels[0];

  return (
    <Stack gap={4} aria-live="polite">
      <Group justify="space-between">
        <Text size="sm">{t('password.strength.label')}</Text>
        <Text size="sm" fw={700} c={colors[score]}>
          {t(label)}
        </Text>
      </Group>
      <Progress value={((score + 1) / 5) * 100} color={colors[score]} aria-hidden />
      {score < minScore && (
        <Text size="sm" c="red">
          {t('password.strength.tooWeak')}
        </Text>
      )}
      {strength.warning !== null && <Text size="sm">{strength.warning}</Text>}
      {strength.suggestions.length > 0 && (
        <List size="sm">
          {strength.suggestions.map((suggestion) => (
            <List.Item key={suggestion}>{suggestion}</List.Item>
          ))}
        </List>
      )}
    </Stack>
  );
}
