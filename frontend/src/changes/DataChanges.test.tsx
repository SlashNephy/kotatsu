import { act, cleanup, render, screen } from '@testing-library/react';
import { useEffect } from 'react';
import { RelayEnvironmentProvider } from 'react-relay';
import {
  Environment,
  Network,
  Observable,
  RecordSource,
  Store,
  type GraphQLResponse,
} from 'relay-runtime';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { GraphQLRequestError } from '../relay/environment';
import {
  DataChangesProvider,
  DataChangesSubscriber,
  settleMs,
  useDataChangeDispatch,
  useDataChanges,
  useSessionChecks,
} from './DataChanges';
import type { ChangeChannel } from './dataChanges';

let dispatch: ReturnType<typeof useDataChangeDispatch> = () => {};

function Probe({ channels = ['RULES'] }: { channels?: readonly ChangeChannel[] }) {
  const current = useDataChangeDispatch();
  // テストから送れるよう、描いた後に外へ渡す。描く間に外の変数を書き換えない。
  useEffect(() => {
    dispatch = current;
  }, [current]);
  const key = useDataChanges(channels);

  return <span data-testid="key">{key}</span>;
}

function send(channel: ChangeChannel, version: number) {
  act(() => dispatch({ channel, version }));
}

function wait(ms: number) {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
}

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('useDataChanges', () => {
  test('続けて届いた変更は、届かなくなってから settleMs 待って、まとめて 1 回だけ反映する', () => {
    render(
      <DataChangesProvider>
        <Probe />
      </DataChangesProvider>,
    );
    const key = () => screen.getByTestId('key').textContent;
    send('RULES', 1);
    expect(key()).toBe('0');

    send('RULES', 2);
    wait(settleMs - 500);
    send('RULES', 3);
    wait(settleMs - 500);
    // 最後の変更から settleMs たっていないので、まだ変えない。
    expect(key()).toBe('0');

    wait(500);
    expect(key()).toBe('2');
  });

  test('見ていない種類が変わっても、値を変えない', () => {
    render(
      <DataChangesProvider>
        <Probe />
      </DataChangesProvider>,
    );
    send('EPG', 1);
    send('EPG', 2);
    wait(settleMs);

    expect(screen.getByTestId('key').textContent).toBe('0');
  });

  test('ログイン中のユーザーの設定の変更も、データの変更と同じく数える', () => {
    render(
      <DataChangesProvider>
        <Probe channels={['VIEWER_SETTINGS']} />
      </DataChangesProvider>,
    );
    // 購読を始めたときに届く今のバージョンでは、読み直さない。
    send('VIEWER_SETTINGS', 7);
    wait(settleMs);
    expect(screen.getByTestId('key').textContent).toBe('0');

    send('VIEWER_SETTINGS', 8);
    send('RULES', 1);
    send('RULES', 2);
    wait(settleMs);
    expect(screen.getByTestId('key').textContent).toBe('1');
  });
});

describe('DataChangesSubscriber', () => {
  // mount は、購読を Relay の環境に渡し、購読をエラーで終える関数を、始めた順に返す。
  function mount() {
    const fails: ((error: Error) => void)[] = [];
    const environment = new Environment({
      network: Network.create(
        () => Observable.create<GraphQLResponse>(() => {}),
        () =>
          Observable.create<GraphQLResponse>((sink) => {
            fails.push((error) => sink.error(error));
          }),
      ),
      store: new Store(new RecordSource()),
    });
    function Checks() {
      return <span data-testid="checks">{useSessionChecks()}</span>;
    }
    render(
      <RelayEnvironmentProvider environment={environment}>
        <DataChangesProvider>
          <DataChangesSubscriber />
          <Checks />
        </DataChangesProvider>
      </RelayEnvironmentProvider>,
    );

    return fails;
  }

  test.each([
    {
      name: 'ログインしていないために拒否されたら、ログインの状態を確認し直し、購読し直す',
      error: new GraphQLRequestError('login required', 401, 'UNAUTHENTICATED'),
      wantChecks: '1',
      wantSubscriptions: 2,
    },
    {
      name: 'ほかの理由で終わったときは、ログインの状態を確認し直さない',
      error: new GraphQLRequestError('HTTP 404', 404, undefined),
      wantChecks: '0',
      wantSubscriptions: 1,
    },
  ])('$name', ({ error, wantChecks, wantSubscriptions }) => {
    const fails = mount();
    expect(fails).toHaveLength(1);

    act(() => {
      fails[0]?.(error);
    });

    expect(screen.getByTestId('checks').textContent).toBe(wantChecks);
    expect(fails).toHaveLength(wantSubscriptions);
  });
});
