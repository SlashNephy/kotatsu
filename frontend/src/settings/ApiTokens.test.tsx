import { MantineProvider } from '@mantine/core';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import '../i18n';
import { createTestEnvironment } from '../test/route';
import { ApiTokens, type ApiTokenItem } from './ApiTokens';
import type { ReauthRun } from './useReauthGate';

afterEach(cleanup);

const run: ReauthRun = (operation, onError) => {
  operation().catch(onError);
};

const token = (id: string): ApiTokenItem => ({
  id,
  name: id,
  createdAt: '2026-12-01T00:00:00Z',
  lastUsedAt: null,
});

describe('ApiTokens', () => {
  test.each([
    {
      name: '古いトークンを取り消しても、発行したトークンは出したままにする',
      index: 0,
      shown: true,
    },
    { name: '発行したトークンを取り消したら、表示を消す', index: 1, shown: false },
  ])('$name', async ({ index, shown }) => {
    const revoked: unknown[] = [];
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'ApiTokensCreateMutation') {
        return {
          data: { createApiToken: { apiToken: { id: 'new' }, token: 'kotatsu_new-token' } },
        };
      }
      revoked.push(variables['id']);

      return { data: { deleteApiToken: variables['id'] } };
    });
    const fail = vi.fn();
    const view = (tokens: ApiTokenItem[]) => (
      <MantineProvider env="test">
        <ApiTokens
          tokens={tokens}
          enabled
          onChanged={() => {}}
          run={run}
          fail={fail}
          environment={environment}
        />
      </MantineProvider>
    );
    const { rerender } = render(view([token('old')]));
    fireEvent.change(screen.getByRole('textbox'), { target: { value: 'new' } });
    fireEvent.click(screen.getByRole('button', { name: 'APIトークンを発行する' }));
    await screen.findByText('kotatsu_new-token');
    rerender(view([token('old'), token('new')]));

    fireEvent.click(screen.getAllByRole('button', { name: '取り消す' })[index]!);
    const dialog = await screen.findByRole('dialog');
    fireEvent.click(within(dialog).getByRole('button', { name: '取り消す' }));
    await waitFor(() => expect(revoked).toEqual([index === 0 ? 'old' : 'new']));
    await act(async () => {});

    expect(screen.queryByText('kotatsu_new-token') !== null).toBe(shown);
    expect(fail).not.toHaveBeenCalled();
  });
});
