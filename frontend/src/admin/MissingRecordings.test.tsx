import { MantineProvider } from '@mantine/core';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { RelayEnvironmentProvider } from 'react-relay';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment } from '../test/route';
import { MissingRecordings } from './MissingRecordings';

afterEach(cleanup);

const recording = {
  recording: {
    id: 'Recording:1',
    name: '架空のドラマ',
    recordedFrom: '2026-11-01T21:00:00+09:00',
    protected: false,
  },
  segments: 1,
  missingSegments: 1,
  deletesRecording: true,
};

// search は、探すたびに results を順に返す環境で欄を出し、「録画を検索」を押す。
async function search(...results: { found: (typeof recording)[]; unavailable: string[] }[]) {
  let next = 0;
  const environment = createTestEnvironment(() => {
    const result = results[next++];

    return {
      data: {
        missingRecordings: result?.found ?? [],
        missingRecordingsUnavailablePools: result?.unavailable ?? [],
      },
    };
  });
  render(
    <MantineProvider env="test">
      <RelayEnvironmentProvider environment={environment}>
        <MissingRecordings />
      </RelayEnvironmentProvider>
    </MantineProvider>,
  );
  await searchAgain();
}

const searchAgain = () =>
  act(async () => fireEvent.click(screen.getByRole('button', { name: '録画を検索' })));

const none = 'ファイルの見つからない録画はありません';

describe('ファイルの見つからない録画の、確認できないプール (#3225)', () => {
  test('どのプールも確認できれば、警告を出さない', async () => {
    await search({ found: [], unavailable: [] });

    expect(await screen.findByText(none)).toBeDefined();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  test('確認できないプールと、ディスクが外れているかもしれないことを出し、録画がないとは言い切らない', async () => {
    await search({ found: [], unavailable: ['archive', 'remote'] });

    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('archive, remote');
    expect(alert.textContent).toContain('ディスクが外れているかもしれない');
    expect(screen.queryByText(none)).toBeNull();
    expect(
      screen.getByText('ほかのプールには、ファイルの見つからない録画はありません'),
    ).toBeDefined();
  });

  test('ほかのプールで見つからない録画は、今までどおり選んで消せる', async () => {
    await search({ found: [recording], unavailable: ['archive'] });

    expect((await screen.findByRole('alert')).textContent).toContain('archive');
    expect(screen.getByRole('checkbox', { name: '架空のドラマ を選択' })).toHaveProperty(
      'checked',
      true,
    );
    expect(screen.getByRole('button', { name: '選択した 1 件をDBから削除' })).toHaveProperty(
      'disabled',
      false,
    );
  });

  test('つなぎ直してから探し直すと、警告を消す', async () => {
    await search({ found: [], unavailable: ['archive'] }, { found: [], unavailable: [] });
    expect(await screen.findByRole('alert')).toBeDefined();

    await searchAgain();

    expect(await screen.findByText(none)).toBeDefined();
    expect(screen.queryByRole('alert')).toBeNull();
  });
});
