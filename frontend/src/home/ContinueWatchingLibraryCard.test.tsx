import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import type { Variables } from 'relay-runtime';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment, renderWithRouter } from '../test/route';
import {
  ContinueWatchingLibraryCard,
  type ContinueWatchingLibraryFileData,
} from './ContinueWatchingLibraryCard';

afterEach(() => {
  cleanup();
});

const file: ContinueWatchingLibraryFileData = {
  id: 'ContinueWatchingLibraryFile:1',
  fileId: '0123456789abcdef0123456789abcdef',
  library: 'archive',
  path: '2024/第12話.ts',
  name: '第12話.ts',
  positionMs: 600_000,
  durationMs: 1_440_000,
  imageUrl: '/internal/media/library/x/thumbnail.jpg?v=0123456789abcdef0123456789abcdef',
};

describe('続きから見るの、ライブラリのファイルのカード (#2297)', () => {
  test('押すと、ライブラリの再生の画面を、そのファイルで開く', async () => {
    await renderWithRouter(
      <ContinueWatchingLibraryCard file={file} first={12} />,
      createTestEnvironment(() => undefined),
    );

    const link = screen.getByRole('link', { name: /第12話\.ts/ });
    const url = new URL(link.getAttribute('href') ?? '', 'http://localhost');

    expect(url.pathname).toBe('/play/library');
    expect(url.searchParams.get('library')).toBe('archive');
    expect(url.searchParams.get('path')).toBe('2024/第12話.ts');
    expect(screen.getByText('archive')).toBeTruthy();
  });

  test('外すボタンは、ファイルを開かずに、ファイルの ID で再生位置を消す', async () => {
    const sent: Variables[] = [];
    await renderWithRouter(
      <ContinueWatchingLibraryCard file={file} first={12} />,
      createTestEnvironment((request, variables) => {
        sent.push(variables);

        return request.name === 'ContinueWatchingLibraryCardMutation'
          ? { data: { clearLibraryWatchPosition: true } }
          : undefined;
      }),
    );

    await act(async () => {
      fireEvent.click(
        screen.getByRole('button', { name: '「第12話.ts」を「続きから見る」から削除' }),
      );
    });

    expect(sent).toEqual([{ fileId: '0123456789abcdef0123456789abcdef' }]);
  });
});
