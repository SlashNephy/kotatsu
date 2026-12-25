import { notifications } from '@mantine/notifications';
import { cleanup, fireEvent, screen } from '@testing-library/react';
import { afterEach, expect, test } from 'vitest';

import { createTestEnvironment, renderWithRouter } from '../test/route';
import { PinButton } from './PinButton';

afterEach(() => {
  cleanup();
  notifications.clean();
});

test('お気に入りの切り替えに失敗したら、伝える', async () => {
  await renderWithRouter(
    <PinButton serviceId="Service:1" serviceName="こたつテレビ" pinned={false} />,
    createTestEnvironment(() => new Error('failed')),
  );

  fireEvent.click(screen.getByRole('button', { pressed: false }));

  expect((await screen.findByRole('alert')).textContent).toContain('操作できませんでした');
});
