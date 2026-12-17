import { cleanup, screen } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';

import { createDemoEnvironment } from '../demo';
import { renderWithRouter } from '../test/route';
import { LoadErrorAlert } from './LoadErrorAlert';
import { GraphQLRequestError } from './requestError';

afterEach(cleanup);

test.each([
  { name: '通信の失敗', status: 503, code: undefined, button: '再試行' },
  {
    name: '画面のバージョンが古い (#2864)',
    status: 400,
    code: 'CLIENT_OUTDATED',
    button: '再読み込み',
  },
])('$name なら、「$button」だけを置く', async ({ status, code, button }) => {
  const error = new GraphQLRequestError('failed', status, code);
  await renderWithRouter(
    <LoadErrorAlert error={error} retry={vi.fn()} />,
    createDemoEnvironment({}).environment,
  );

  const buttons = await screen.findAllByRole('button');
  expect(buttons.map((item) => item.textContent)).toEqual([button]);
});
