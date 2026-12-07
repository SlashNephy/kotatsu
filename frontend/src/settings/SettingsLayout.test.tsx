import { cleanup, screen } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment, renderWithRouter } from '../test/route';
import { SettingsLayout } from './SettingsLayout';

afterEach(() => {
  cleanup();
});

// renderLayout は、自分の権限を role にして、設定の枠を描く。
async function renderLayout(role: 'ADMIN' | 'MEMBER' | Error) {
  const environment = createTestEnvironment(() =>
    role instanceof Error ? role : { data: { viewer: { id: 'viewer', role } } },
  );
  await renderWithRouter(
    <SettingsLayout narrow>
      <p>本文</p>
    </SettingsLayout>,
    environment,
  );
  // 個人の設定の項目は、自分の権限を読む前から出す。
  await screen.findByRole('link', { name: 'プレイヤー' });
}

describe('SettingsLayout', () => {
  test('管理者には、個人の設定に続けて管理者向けの画面の項目を出す', async () => {
    await renderLayout('ADMIN');

    expect(await screen.findByRole('link', { name: 'ジョブ' })).toBeTruthy();
    expect(screen.getByRole('link', { name: '外部との通信' })).toBeTruthy();
    expect(screen.getByText('本文')).toBeTruthy();
  });

  test('管理者でなければ、管理者向けの画面の項目を出さない', async () => {
    await renderLayout('MEMBER');

    expect(screen.getByRole('link', { name: '外部との通信' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'ジョブ' })).toBeNull();
  });

  test('自分の権限を読めなくても、個人の設定の項目と本文は出す', async () => {
    await renderLayout(new Error('failed'));

    expect(screen.queryByRole('link', { name: 'ジョブ' })).toBeNull();
    expect(screen.getByText('本文')).toBeTruthy();
  });
});
