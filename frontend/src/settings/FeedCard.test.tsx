import { MantineProvider } from '@mantine/core';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { CalendarDays } from 'lucide-react';
import { afterEach, describe, expect, test } from 'vitest';

import '../i18n';
import { FeedCard } from './FeedCard';

// setClipboard は、ブラウザのクリップボードを替える。
function setClipboard(writeText: () => Promise<void>) {
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
}

function renderCard(urls: string[]) {
  render(
    <MantineProvider env="test">
      <FeedCard
        icon={CalendarDays}
        title="予約のカレンダー"
        description="説明"
        issuedMessage="発行しました"
        emptyMessage="発行していません"
        createLabel="発行"
        feed={null}
        issued={urls.map((url) => ({ url }))}
        onCloseIssued={() => {}}
        onCreate={() => {}}
        onRevoke={() => {}}
      />
    </MantineProvider>,
  );
}

afterEach(() => {
  cleanup();
  Reflect.deleteProperty(navigator, 'clipboard');
});

describe('FeedCard', () => {
  // HTTP で開いていると、クリップボードがない。
  test('発行した URL をコピーできなければ画面に示し、URL は出したままにする', async () => {
    renderCard(['http://tv.example/feed']);

    fireEvent.click(screen.getByRole('button', { name: 'コピー' }));
    expect((await screen.findByRole('alert')).textContent).toContain('コピーできませんでした');
    expect(screen.getByText('http://tv.example/feed')).toBeTruthy();
  });

  test('2 つの URL のうち、コピーできなかった方にだけ失敗を示す', async () => {
    setClipboard(() => Promise.reject(new Error('denied')));
    renderCard(['http://tv.example/playlist', 'http://tv.example/guide']);

    fireEvent.click(screen.getAllByRole('button', { name: 'コピー' })[1]!);
    await screen.findByRole('alert');
    expect(screen.getAllByRole('alert')).toHaveLength(1);
  });
});
