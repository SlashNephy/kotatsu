import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import type { Variables } from 'relay-runtime';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createTestEnvironment, renderRoute } from '../../test/route';
import { Route } from './backup';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const keyA = 'age1000aznq0kvdaya52s5v2fe55y3sy2m4m908tuvj24h99mdvc952s699zfj';
const keyB = 'age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p';
// 耐量子の公開鍵 (ML-KEM-768 と X25519 の組み合わせ) の形。age-keygen 1.4 は既定でこの形の公開鍵を作る。画面は形だけを確認する。
const pqKey = `age1pq1${'qpzry9x8gf2tvdw0s3jn54khce6mua7l'.repeat(61)}`;

type Run = {
  manual: boolean;
  startedAt: string;
  finishedAt: string;
  fileName: string | null;
  size: number | null;
  error: string | null;
};

// serve は、サーバーのバックアップの設定を持ち、保存されたら送った項目を当てる環境を作る。sent は、送った mutation の変数。
function serve(recipients: string[], latestRun: Run | null) {
  let settings = { recipients, intervalHours: 24, generations: 7 };
  const sent: { name: string; variables: Variables }[] = [];
  const answer = (name: string, field: string, variables: Variables) => {
    sent.push({ name, variables });

    return { data: { [field]: { settings: { updatedAt: '2026-11-17T00:00:01Z' } } } };
  };
  const environment = createTestEnvironment((request, variables) => {
    switch (request.name) {
      case 'backupMutation':
        settings = { ...settings, ...(variables.input as Partial<typeof settings>) };

        return answer(request.name, 'updateBackupSettings', variables);
      case 'backupAddRecipientMutation':
        settings = { ...settings, recipients: [...settings.recipients, variables.recipient] };

        return answer(request.name, 'addBackupRecipient', variables);
      case 'backupRemoveRecipientMutation':
        settings = {
          ...settings,
          recipients: settings.recipients.filter((key) => key !== variables.recipient),
        };

        return answer(request.name, 'removeBackupRecipient', variables);
      case 'backupRunMutation':
        return answer(request.name, 'runBackup', variables);
      default:
        return {
          data: {
            backup: { settings: { ...settings, updatedAt: '2026-11-17T00:00:00Z' }, latestRun },
          },
        };
    }
  });

  return { environment, sent };
}

// confirmRemove は、一覧の最初の「削除」を押し、確認のダイアログで確定する。
async function confirmRemove() {
  await act(async () => fireEvent.click(screen.getAllByRole('button', { name: '削除' })[0]!));
  const dialog = within(screen.getByRole('dialog'));
  await act(async () => fireEvent.click(dialog.getByRole('button', { name: '削除' })));
}

describe('バックアップの設定 (#1926)', () => {
  test('最後のバックアップが失敗していれば、理由を出す', async () => {
    const { environment } = serve([keyA], {
      manual: false,
      startedAt: '2026-11-17T03:00:00Z',
      finishedAt: '2026-11-17T03:00:01Z',
      fileName: null,
      size: null,
      error: 'the backup directory (backup.dir) is not configured on nekonote',
    });
    await renderRoute(Route, '/admin/backup', '/admin/backup', environment);

    expect(await screen.findByText(/バックアップできませんでした（定期）/)).toBeDefined();
    expect(screen.getByText(/backup\.dir\) is not configured/)).toBeDefined();
  });

  test('公開鍵がなければ、今すぐバックアップするボタンを押せない', async () => {
    const { environment } = serve([], null);
    await renderRoute(Route, '/admin/backup', '/admin/backup', environment);

    expect(await screen.findByText('まだバックアップしていません')).toBeDefined();
    const run = screen.getByRole('button', { name: '今すぐバックアップする' });
    expect(run.hasAttribute('disabled') || run.getAttribute('data-disabled') === 'true').toBe(true);
  });

  test('公開鍵は、足したらすぐ、消すときは確認してから、そのキーだけを送る', async () => {
    const { environment, sent } = serve([keyA], null);
    await renderRoute(Route, '/admin/backup', '/admin/backup', environment);
    await screen.findByText(keyA);

    const input = screen.getByRole('textbox', { name: '公開鍵を追加' });
    fireEvent.change(input, { target: { value: 'AGE-SECRET-KEY-1ABC' } });
    expect(
      screen.getByText('公開鍵の形式が正しくありません。age1で始まる公開鍵を入力してください'),
    ).toBeDefined();
    fireEvent.change(input, { target: { value: keyB } });
    await act(async () => fireEvent.click(screen.getByRole('button', { name: '追加' })));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toEqual({ name: 'backupAddRecipientMutation', variables: { recipient: keyB } });
    await screen.findByText(keyB);

    await confirmRemove();
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]).toEqual({
      name: 'backupRemoveRecipientMutation',
      variables: { recipient: keyA },
    });
    await waitFor(() => expect(screen.queryByText(keyA)).toBeNull());
    expect(screen.getByText(keyB)).toBeDefined();
  });

  test('耐量子の公開鍵 (age1pq1...) も足せる', async () => {
    const { environment, sent } = serve([keyA], null);
    await renderRoute(Route, '/admin/backup', '/admin/backup', environment);
    await screen.findByText(keyA);

    // 端末の折り返しのまま貼り付けても、改行と空白を除いた公開鍵を足す。
    fireEvent.change(screen.getByRole('textbox', { name: '公開鍵を追加' }), {
      target: { value: `${pqKey.slice(0, 1000)}\n  ${pqKey.slice(1000)}\n` },
    });
    expect(
      screen.queryByText('公開鍵の形式が正しくありません。age1で始まる公開鍵を入力してください'),
    ).toBeNull();
    await act(async () => fireEvent.click(screen.getByRole('button', { name: '追加' })));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]!.variables).toEqual({ recipient: pqKey });
    // 2000 字ほどの公開鍵は、一覧では先頭と末尾だけを出す。
    expect(await screen.findByText(`${pqKey.slice(0, 32)}…${pqKey.slice(-16)}`)).toBeDefined();
  });

  test('今すぐバックアップすると、頼んだことを出す', async () => {
    const { environment, sent } = serve([keyA], null);
    await renderRoute(Route, '/admin/backup', '/admin/backup', environment);

    await act(async () =>
      fireEvent.click(await screen.findByRole('button', { name: '今すぐバックアップする' })),
    );
    await waitFor(() => expect(sent.map((s) => s.name)).toEqual(['backupRunMutation']));
    expect(await screen.findByText(/バックアップを頼みました/)).toBeDefined();
  });
});
