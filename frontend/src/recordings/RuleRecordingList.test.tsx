import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment, renderWithRouter } from '../test/route';
import type { RecordingListSearch } from './listSearch';
import { RuleRecordingList } from './RuleRecordingList';

afterEach(() => {
  cleanup();
});

// recording は、ルールで録った録画。
function recording(id: string, name: string) {
  return { node: { id, name, startAt: '2026-11-20T12:00:00Z', thumbnailUrl: null } };
}

const environment = () =>
  createTestEnvironment(() => ({
    data: {
      recordings: {
        edges: ['1', '2'].map((id) => recording(`Recording:${id}`, `霧笛の港 #${id}`)),
      },
    },
  }));

describe('同じルールで録った録画の一覧', () => {
  test.each<{ name: string; search: RecordingListSearch | undefined }>([
    { name: '絞り込んだ一覧から開いた', search: { rule: 'Rule:1', from: '2026-11-01' } },
    { name: '一覧から開いていない', search: undefined },
  ])('$name 再生からほかの録画へ移っても、元の一覧のクエリを保つ (#2146)', async ({ search }) => {
    const { router } = await renderWithRouter(
      <RuleRecordingList ruleId="Rule:1" ruleName="霧笛の港" recordingId="Recording:1" />,
      environment(),
    );
    await act(() =>
      router.navigate({
        to: '/',
        state: search === undefined ? {} : { recordingsSearch: search },
      }),
    );

    fireEvent.click(await screen.findByRole('link', { name: /霧笛の港 #2/ }));

    await waitFor(() =>
      expect(decodeURIComponent(router.state.location.pathname)).toBe(
        '/play/recording/Recording:2',
      ),
    );
    expect(router.state.location.state.recordingsSearch).toEqual(search);
  });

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
