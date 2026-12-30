import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createDemoEnvironment, renderRoute } from '../../test/route';
import { Route } from './security';

afterEach(cleanup);

// openRenaming は、パスキー「スマートフォン」の名前を変えるダイアログを開き、名前を「電話」にして送る。
// fails なら、サーバーが保存を拒否する。返す renamed は、サーバーに届いた変更。
async function openRenaming(fails: boolean) {
  let name = 'スマートフォン';
  const renamed: { id: string; name: string }[] = [];
  const passkey = () => ({
    __typename: 'Passkey',
    id: 'Passkey:1',
    name,
    createdAt: '2026-11-05T12:00:00+09:00',
    lastUsedAt: null,
    deletable: true,
  });
  const environment = createDemoEnvironment({
    passkeys: () => [passkey()],
    renamePasskey: (args: { id: string; name: string }) => {
      renamed.push({ id: args.id, name: args.name });
      if (fails) {
        throw new Error('unavailable');
      }
      name = args.name;

      return passkey();
    },
  });
  await renderRoute(Route, '/settings/security', '/settings/security', environment);
  fireEvent.click(await screen.findByRole('button', { name: 'スマートフォンの操作' }));
  fireEvent.click(await screen.findByRole('menuitem', { name: '名前を変更' }));
  const dialog = await screen.findByRole('dialog', { name: 'パスキーの名前を変更' });
  fireEvent.change(within(dialog).getByRole('textbox', { name: 'パスキーの名前' }), {
    target: { value: '電話' },
  });
  await act(async () =>
    fireEvent.click(within(dialog).getByRole('button', { name: '名前を変更' })),
  );

  return { dialog, renamed };
}

describe('パスキーの名前の変更', () => {
  test('ダイアログで入れた名前に変え、ダイアログを閉じる', async () => {
    const { dialog, renamed } = await openRenaming(false);

    expect(renamed).toEqual([{ id: 'Passkey:1', name: '電話' }]);
    await waitFor(() => expect(dialog.isConnected).toBe(false));
    expect(await screen.findByRole('button', { name: '電話の操作' })).toBeTruthy();
  });

  test('保存できなければ、入れた名前を残したまま、送り直せるようにする', async () => {
    const { dialog, renamed } = await openRenaming(true);

    expect(renamed).toHaveLength(1);
    await waitFor(() =>
      expect(
        within(dialog).getByRole<HTMLButtonElement>('button', { name: '名前を変更' }).disabled,
      ).toBe(false),
    );
    expect(
      within(dialog).getByRole<HTMLInputElement>('textbox', { name: 'パスキーの名前' }).value,
    ).toBe('電話');
  });
});

describe('パスキーの削除', () => {
  test.each([
    { name: '消せるパスキー', deletable: true },
    { name: 'パスワードのないユーザーの最後のパスキー', deletable: false },
  ])('$name', async ({ deletable }) => {
    const environment = createDemoEnvironment({
      passkeys: () => [
        {
          __typename: 'Passkey',
          id: 'Passkey:1',
          name: 'スマートフォン',
          createdAt: '2026-11-05T12:00:00+09:00',
          lastUsedAt: null,
          deletable,
        },
      ],
    });
    await renderRoute(Route, '/settings/security', '/settings/security', environment);
    fireEvent.click(await screen.findByRole('button', { name: 'スマートフォンの操作' }));

    const item = await screen.findByRole<HTMLButtonElement>('menuitem', { name: '削除' });
    expect(item.disabled).toBe(!deletable);
    const reason = screen.queryByText(
      'パスワードを設定していないので、最後のパスキーは削除できません',
    );
    expect(reason === null).toBe(deletable);
  });
});
