import { MantineProvider } from '@mantine/core';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { Suspense, use, type ReactNode } from 'react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import '../i18n';
import { authApi } from '../auth/api';
import { SudoCheck, SudoGate } from './SudoGate';

const methods = {
  totp: true,
  recoveryCode: false,
  passkey: false,
  oidc: { enabled: false, displayName: '', linked: false },
};

const sudoDescription =
  'ここには重要な操作があるので、出す前に、本人であることをもう一度確かめます。';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

// renderInAct は、use で待つ部品を描く。await した act の中で描かないと、待った後の描き直しが進まない。
const renderInAct = (node: ReactNode) =>
  act(async () => void render(<MantineProvider env="test">{node}</MantineProvider>));

const renderGate = () =>
  renderInAct(
    <SudoGate methods={methods} returnTo="/settings/security">
      <p>重要な操作</p>
    </SudoGate>,
  );

describe('SudoGate (#981)', () => {
  test('直近に認証していれば、そのまま中身を出す', async () => {
    vi.spyOn(authApi, 'reauthenticationStatus').mockResolvedValue({
      authenticatedAt: '2026-10-23T03:00:00Z',
      recent: true,
    });

    await renderGate();

    expect(await screen.findByText('重要な操作')).toBeTruthy();
    expect(screen.queryByText(sudoDescription)).toBeNull();
  });

  test('再認証が要るなら、中身の代わりに本人確認を出す', async () => {
    vi.spyOn(authApi, 'reauthenticationStatus').mockResolvedValue({
      authenticatedAt: '2026-10-23T03:00:00Z',
      recent: false,
    });

    await renderGate();

    expect(await screen.findByText(sudoDescription)).toBeTruthy();
    expect(screen.queryByText('重要な操作')).toBeNull();
  });

  test('SudoCheck の中では、画面のデータを読む間に問い合わせ、1 つの読み込みで両方を待つ', async () => {
    let answer: (status: { authenticatedAt: string; recent: boolean }) => void = () => undefined;
    const status = vi
      .spyOn(authApi, 'reauthenticationStatus')
      .mockReturnValue(new Promise((resolve) => (answer = resolve)));
    let load: (text: string) => void = () => undefined;
    const data = new Promise<string>((resolve) => (load = resolve));
    function Page() {
      const text = use(data);

      return (
        <SudoGate methods={methods} returnTo="/settings/security">
          <p>{text}</p>
        </SudoGate>
      );
    }
    await renderInAct(
      <SudoCheck>
        <Suspense fallback={<p>読み込み中</p>}>
          <Page />
        </Suspense>
      </SudoCheck>,
    );
    const loading = screen.getByText('読み込み中');
    expect(status).toHaveBeenCalled();

    await act(async () => load('重要な操作'));
    // 読み込みの表示を作り直さず、同じものを出し続ける。
    expect(screen.getByText('読み込み中')).toBe(loading);
    expect(screen.queryByRole('status')).toBeNull();

    await act(async () => answer({ authenticatedAt: '2026-10-23T03:00:00Z', recent: true }));
    expect(await screen.findByText('重要な操作')).toBeTruthy();
    expect(screen.queryByText('読み込み中')).toBeNull();
  });

  test('確かめられなければ、中身を出す (必要なら、操作のときに再認証を求められる)', async () => {
    vi.spyOn(authApi, 'reauthenticationStatus').mockRejectedValue(new Error('offline'));

    await renderGate();

    expect(await screen.findByText('重要な操作')).toBeTruthy();
  });

  test('本人確認を終えたら、中身を出す', async () => {
    vi.spyOn(authApi, 'reauthenticationStatus').mockResolvedValue({
      authenticatedAt: '2026-10-23T03:00:00Z',
      recent: false,
    });
    const reauthenticate = vi
      .spyOn(authApi, 'reauthenticate')
      .mockResolvedValue({ authenticatedAt: '2026-10-23T04:00:00Z' });
    await renderInAct(
      <SudoGate
        methods={{ ...methods, totp: false, recoveryCode: true }}
        returnTo="/settings/security"
      >
        <p>重要な操作</p>
      </SudoGate>,
    );

    fireEvent.change(await screen.findByLabelText(/いまのパスワード/), {
      target: { value: 'kotatsu' },
    });
    fireEvent.change(screen.getByLabelText(/リカバリーコード/), {
      target: { value: 'abcde-fghij' },
    });
    fireEvent.click(screen.getByRole('button', { name: '確認' }));

    expect(await screen.findByText('重要な操作')).toBeTruthy();
    expect(reauthenticate).toHaveBeenCalledWith('kotatsu', 'recovery_code', 'abcde-fghij');
  });
});
