import { act, cleanup, screen } from '@testing-library/react';
import { Environment, Network, RecordSource, Store, type GraphQLResponse } from 'relay-runtime';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createRootValue } from '../../../demo/data';
import { documentText } from '../../../demo/documents';
import { createEventHub } from '../../../demo/events';
import { createExecutor } from '../../../demo/executor';
import { renderRoutes } from '../../../test/route';
import { Route as Recordings } from '../../recordings/index';
import { Route } from './$recordingId';

// 映像は再生せず、再生を始める位置 (秒) だけを出す。
vi.mock('../../../yunomi/VodPlayer', () => ({
  VodPlayer: ({ source }: { source: { opening: { at: number } } }) => (
    <output aria-label="再生を始める位置">{source.opening.at}</output>
  ),
}));

afterEach(cleanup);

describe('録画の再生を始める位置', () => {
  test('ほかの端末で続きを見た後に開き直すと、進めた位置から始める', async () => {
    const executor = createExecutor(createRootValue(createEventHub(), Date.now()));
    const environment = new Environment({
      network: Network.create(
        async (request, variables) =>
          (await executor.execute(documentText(request), variables)) as GraphQLResponse,
      ),
      store: new Store(new RecordSource()),
    });
    const listed = await executor.execute(
      '{ recordings(first: 25) { edges { node { id endAt } } } }',
      {},
    );
    // 録画中の番組は、録画した分しか再生できない。デモの録画の先頭は、時刻によって録画中のことがあるので、放送の終わったものを選ぶ。
    const { id } = (
      listed.data as { recordings: { edges: { node: { id: string; endAt: string } }[] } }
    ).recordings.edges.find(({ node }) => Date.parse(node.endAt) < Date.now())!.node;
    // watchTo は、ほかの端末で seconds 秒まで見たことにする。
    const watchTo = (seconds: number) =>
      executor.execute(
        'mutation ($id: ID!, $positionMs: Int64!) { saveWatchPosition(id: $id, positionMs: $positionMs) { id } }',
        { id, positionMs: seconds * 1_000 },
      );
    const opened = async () =>
      (await screen.findByRole('status', { name: '再生を始める位置' })).textContent;

    // 前回の位置の 5 秒手前から始める (設計書 7.5)。
    await watchTo(100);
    const { router } = await renderRoutes(
      [
        [Recordings, '/recordings/'],
        [Route, '/play/recording/$recordingId'],
      ],
      `/play/recording/${encodeURIComponent(id)}`,
      environment,
    );
    expect(await opened()).toBe('95');

    await act(() => router.navigate({ to: '/recordings' }));
    await watchTo(300);
    await act(() =>
      router.navigate({ to: '/play/recording/$recordingId', params: { recordingId: id } }),
    );

    expect(await opened()).toBe('295');
  });
});
