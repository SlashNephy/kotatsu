import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import type { GraphQLResponse } from 'relay-runtime';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { authApi } from '../../auth/api';
import { createTestEnvironment, renderRoute } from '../../test/route';
import { Route } from './password';

const newPassword = 'kotatsu-mikan-neko-2026';
const partial = 'kotatsu-mikan-neko';

// answerStatus は、直近に認証したかどうかの問い合わせに答える。呼ぶまで答えない。
let answerStatus: (recent: boolean) => void = () => {};
let failStatus: () => void = () => {};

beforeEach(() => {
  vi.spyOn(authApi, 'oidcStatus').mockResolvedValue({
    enabled: false,
    displayName: '',
    linked: false,
  });
  vi.spyOn(authApi, 'reauthenticationStatus').mockReturnValue(
    new Promise((resolve, reject) => {
      answerStatus = (recent) => resolve({ authenticatedAt: '2026-10-23T03:00:00Z', recent });
      failStatus = () => reject(new Error('offline'));
    }),
  );
  vi.spyOn(authApi, 'reauthenticate').mockResolvedValue({
    authenticatedAt: '2026-10-23T04:00:00Z',
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

// open は、画面を開く。sent は、変えるために送ったパスワード。expired の間は、変えようとすると再認証を求める。
async function open(expired = { value: false }, url = '/settings/password') {
  const sent: string[] = [];
  // held は、変える要求への応答を待たせる。null なら待たせない。
  const held: { wait: Promise<void> | null } = { wait: null };
  const environment = createTestEnvironment(async (request, variables) => {
    if (request.name === 'passwordChangeMutation') {
      sent.push(variables.password as string);
      const needsReauthentication = expired.value;
      await held.wait;

      return needsReauthentication
        ? ({
            data: null,
            errors: [{ message: 'reauth', extensions: { code: 'REAUTHENTICATION_REQUIRED' } }],
          } as unknown as GraphQLResponse)
        : { data: { changePassword: true } };
    }

    return {
      data: {
        viewer: { id: 'User:1', username: 'mikan', displayName: 'みかん' },
        secondFactors: { totp: false, remainingRecoveryCodes: 8 },
        passkeys: [],
      },
    };
  });
  await renderRoute(Route, '/settings/password', url, environment);

  return { sent, held };
}

const field = () => screen.findByLabelText<HTMLInputElement>(/新しいパスワード/);
const type = (input: HTMLInputElement, value: string) =>
  fireEvent.change(input, { target: { value } });

async function press() {
  const button = screen.getByRole('button', { name: '変更する' });
  await waitFor(() => expect(button).toHaveProperty('disabled', false));
  await act(async () => fireEvent.click(button));
}

async function reauthenticate() {
  type(await screen.findByLabelText<HTMLInputElement>(/いまのパスワード/), 'kotatsu');
  type(screen.getByLabelText<HTMLInputElement>(/リカバリーコード/), 'abcde-fghij');
  await act(async () => fireEvent.click(screen.getByRole('button', { name: '確認' })));
}

describe('開いたときの本人確認', () => {
  test('再認証が要るかが分かるまで、入力を始めさせない', async () => {
    const { sent } = await open();
    expect(screen.queryByLabelText(/新しいパスワード/)).toBeNull();

    await act(async () => answerStatus(false));
    await reauthenticate();

    expect((await field()).value).toBe('');
    expect(sent).toEqual([]);
  });

  test.each([
    { name: '直近に認証していれば', answer: () => answerStatus(true) },
    { name: '確認できなくても', answer: () => failStatus() },
  ])('$name、入力させる', async ({ answer }) => {
    await open();
    await act(async () => answer());

    expect((await field()).value).toBe('');
  });

  test('IdP での再認証に失敗して戻ったら、理由を本人確認と一緒に出す', async () => {
    await open(undefined, '/settings/password?error=oidc_denied');
    await act(async () => answerStatus(false));

    expect(await screen.findByLabelText(/いまのパスワード/)).toBeTruthy();
    expect(screen.getByRole('alert')).toBeTruthy();
  });
});

describe('変えようとしたときの再認証', () => {
  test('終えたら、押したときのパスワードで変える', async () => {
    const expired = { value: true };
    const { sent, held } = await open(expired);
    await act(async () => answerStatus(true));
    type(await field(), newPassword);
    let release: () => void = () => {};
    held.wait = new Promise((resolve) => {
      release = resolve;
    });
    await press();
    // 応答を待つ間に、欄を書き換えた。
    type(await field(), partial);
    await act(async () => release());
    expired.value = false;
    await reauthenticate();

    await waitFor(() => expect(sent).toEqual([newPassword, newPassword]));
    expect((await screen.findByRole('status')).textContent).toBe('パスワードを変更しました');
  });

  test('やめたら、変えずに、入力を残す', async () => {
    const { sent } = await open({ value: true });
    await act(async () => answerStatus(true));
    type(await field(), newPassword);
    await press();
    await act(async () =>
      fireEvent.click(await screen.findByRole('button', { name: /キャンセル/ })),
    );

    expect((await field()).value).toBe(newPassword);
    expect(sent).toEqual([newPassword]);
  });
});
