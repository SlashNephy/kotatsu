import { cleanup, screen } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment, renderWithRouter } from '../test/route';
import { RuleRecordingList } from './RuleRecordingList';

afterEach(() => {
  cleanup();
});

// recording は、ルールで録った録画。
function recording(id: string, name: string) {
  return { node: { id, name, startAt: '2026-11-20T12:00:00Z', thumbnailUrl: null } };
}

describe('RuleRecordingList', () => {
  test('録画の再生を開き直したら、その間に増えた、同じルールの録画を足す', async () => {
    const edges = [
      recording('Recording:1', '霧笛の港 #1'),
      recording('Recording:2', '霧笛の港 #2'),
    ];
    let sent = 0;
    const environment = createTestEnvironment(() => {
      sent += 1;

      return { data: { recordings: { edges: [...edges] } } };
    });
    const open = () =>
      renderWithRouter(
        <RuleRecordingList ruleId="Rule:1" ruleName="霧笛の港" recordingId="Recording:1" />,
        environment,
      );
    await open();
    expect(await screen.findByRole('link', { name: /霧笛の港 #2/ })).toBeTruthy();
    expect(sent).toBe(1);
    cleanup();
    edges.unshift(recording('Recording:3', '霧笛の港 #3'));

    await open();

    expect(sent).toBe(2);
    expect(await screen.findByRole('link', { name: /霧笛の港 #3/ })).toBeTruthy();
  });
});
