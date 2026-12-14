import { MantineProvider } from '@mantine/core';
import { cleanup, render, screen, within } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, expect, test } from 'vitest';

import '../i18n';
import { PageBreadcrumbs } from './PageBreadcrumbs';

afterEach(cleanup);

test('親の画面は名前の文字だけをリンクにし、今いる画面は押せない文字にする', () => {
  render(
    <MantineProvider env="test">
      <PageBreadcrumbs
        items={[
          {
            label: '設定',
            renderRoot: ({ children, ...props }) => (
              <a {...props} href="/settings">
                {children as ReactNode}
              </a>
            ),
          },
          { label: 'アイコン' },
        ]}
      />
    </MantineProvider>,
  );

  const nav = screen.getByRole('navigation', { name: 'パンくずリスト' });
  expect(
    within(nav)
      .getAllByRole('link')
      .map((link) => link.textContent),
  ).toEqual(['設定']);
  expect(within(nav).getByText('アイコン').getAttribute('aria-current')).toBe('page');
});
