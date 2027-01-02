import { act, cleanup, render, screen } from '@testing-library/react';
import { startTransition, StrictMode, Suspense } from 'react';
import { RelayEnvironmentProvider } from 'react-relay';
import { afterEach, describe, expect, test } from 'vitest';

import timeZoneQuery, {
  type timeZoneQuery as TimeZoneQuery,
} from '../futon/__generated__/timeZoneQuery.graphql';
import { createTestEnvironment } from '../test/route';
import { useLazyLoadQuery } from './useLazyLoadQuery';

afterEach(() => {
  cleanup();
});

// TimeZone は、引数のない小さなクエリを読むだけの部品。描いたキーも出す。
// 読み直した値はストアに入るので、キーを変える前の画面も、新しい値で描き直される。値だけでは、キーが変わったかを見分けられない。
function TimeZone({ fetchKey }: { fetchKey: number }) {
  const { timeZone } = useLazyLoadQuery<TimeZoneQuery>(
    timeZoneQuery,
    {},
    { fetchPolicy: 'network-only', fetchKey },
  );

  return (
    <p>
      キー {fetchKey}: {timeZone}
    </p>
  );
}

// setup は、問い合わせるたびに違う値 (1 回目、2 回目、…) を返すサーバーの環境と、それを使う画面を作る。
function setup() {
  const counter = { requests: 0 };
  const environment = createTestEnvironment(async () => {
    counter.requests++;
    const timeZone = `${counter.requests} 回目`;
    await new Promise((resolve) => setTimeout(resolve, 5));

    return { data: { timeZone } };
  });
  const screenOf = (fetchKey: number) => (
    <StrictMode>
      <RelayEnvironmentProvider environment={environment}>
        <Suspense fallback={<p>読み込み中</p>}>
          <TimeZone fetchKey={fetchKey} />
        </Suspense>
      </RelayEnvironmentProvider>
    </StrictMode>
  );

  return { counter, environment, screenOf };
}

// settle は、問い合わせを繰り返していれば、何度も送れるだけ待つ。
const settle = () => new Promise((resolve) => setTimeout(resolve, 300));

describe('サーバーから必ず読む読み込み (network-only)', () => {
  test('開発中の StrictMode が effect を二度走らせても、読み込みを繰り返さない', async () => {
    const { counter, screenOf } = setup();
    render(screenOf(0));

    await screen.findByText('キー 0: 1 回目');
    await settle();
    expect(screen.getByText('キー 0: 1 回目')).toBeTruthy();
    expect(counter.requests).toBe(1);
  });

  test('読み込みのキーが変わったときと、開き直したときは、サーバーから読み直す', async () => {
    const { counter, screenOf } = setup();
    const view = render(screenOf(0));
    await screen.findByText('キー 0: 1 回目');

    view.rerender(screenOf(1));
    await screen.findByText('キー 1: 2 回目');
    await settle();
    expect(counter.requests).toBe(2);

    view.unmount();
    render(screenOf(1));
    await screen.findByText('キー 1: 3 回目');
    await settle();
    expect(counter.requests).toBe(3);
  });

  test('待つ表示を挟まずにキーを変えて元に戻したときも、サーバーから読み直す', async () => {
    const { counter, screenOf } = setup();
    const view = render(screenOf(0));
    await screen.findByText('キー 0: 1 回目');
    await settle();

    await act(async () => startTransition(() => view.rerender(screenOf(1))));
    await screen.findByText('キー 1: 2 回目');
    await act(async () => startTransition(() => view.rerender(screenOf(0))));
    await screen.findByText('キー 0: 3 回目');
    await settle();
    expect(counter.requests).toBe(3);
  });
});
