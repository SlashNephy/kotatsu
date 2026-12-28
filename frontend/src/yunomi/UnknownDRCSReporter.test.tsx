import { act, cleanup, render } from '@testing-library/react';
import { RelayEnvironmentProvider } from 'react-relay';
import type { Variables } from 'relay-runtime';
import { afterEach, expect, test, vi } from 'vitest';

import { createTestEnvironment } from '../test/route';
import { reportDRCS, resetDRCSForTest } from './drcs';
import { UnknownDRCSReporter } from './UnknownDRCSReporter';

afterEach(() => {
  cleanup();
  resetDRCSForTest();
  vi.useRealTimers();
});

// UnknownDRCSReporter は、aribb24.js の 1 画素のビット数を、サーバーが読む階調の数に変えて送る (#2926)。
test('外字の 1 画素のビット数を階調の数に変え、30 秒ごとに送る', async () => {
  vi.useFakeTimers();
  const sent: Variables[] = [];
  const environment = createTestEnvironment((request, variables) => {
    if (request.name === 'UnknownDRCSReporterMutation') {
      sent.push(variables);
    }

    return { data: { reportUnknownDrcs: true } };
  });
  render(
    <RelayEnvironmentProvider environment={environment}>
      <UnknownDRCSReporter />
    </RelayEnvironmentProvider>,
  );
  // 4 階調 (1 画素 2 ビット) の 2 画素四方の外字と、2 階調 (1 画素 1 ビット) の 4 画素四方の外字。
  reportDRCS([
    { tag: 'DRCS', width: 2, height: 2, depth: 2, binary: new Uint8Array([0x1b]).buffer },
    { tag: 'DRCS', width: 4, height: 4, depth: 1, binary: new Uint8Array([0x12, 0x34]).buffer },
  ]);

  await act(async () => {
    await vi.advanceTimersByTimeAsync(30_000);
  });

  expect(sent).toEqual([
    {
      glyphs: [
        { width: 2, height: 2, depth: 4, pattern: 'Gw==' },
        { width: 4, height: 4, depth: 2, pattern: 'EjQ=' },
      ],
    },
  ]);
});
