import { MantineProvider } from '@mantine/core';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { RelayEnvironmentProvider } from 'react-relay';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment } from '../test/route';
import { MissingRecordings } from './MissingRecordings';

afterEach(cleanup);

describe('片付けたときに録画が残るかの表示 (#3301)', () => {
  test.each([
    {
      name: '動画も残っていなければ、録画ごと消すと出す',
      row: { segments: 2, missingSegments: 2, deletesRecording: true },
      want: 'すべて (録画ごと消します)',
    },
    {
      name: '変換した MP4 などが残っていれば、録画は残すと出す',
      row: { segments: 2, missingSegments: 2, deletesRecording: false },
      want: 'すべて (MP4などの動画があるので、録画は残します)',
    },
    {
      name: '一部だけなら、見つからない分だけ消すと出す',
      row: { segments: 3, missingSegments: 1, deletesRecording: false },
      want: '3 個のうち 1 個 (見つからない分だけ消します)',
    },
  ])('$name', async ({ row, want }) => {
    const recording = {
      id: 'Recording:1',
      name: '架空のドラマ',
      recordedFrom: '2026-11-11T00:00:00+09:00',
      protected: false,
    };
    const environment = createTestEnvironment(() => ({
      data: { missingRecordings: [{ recording, ...row }] },
    }));
    render(
      <MantineProvider env="test">
        <RelayEnvironmentProvider environment={environment}>
          <MissingRecordings />
        </RelayEnvironmentProvider>
      </MantineProvider>,
    );
    await act(async () => fireEvent.click(screen.getByRole('button', { name: '録画を検索' })));

    expect(await screen.findByText(want)).toBeDefined();
  });
});
