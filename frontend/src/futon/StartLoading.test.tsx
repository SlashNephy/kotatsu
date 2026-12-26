import { act, cleanup, render, screen } from '@testing-library/react';
import { Suspense, use } from 'react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { StartLoading } from './StartLoading';

afterEach(cleanup);

// source は、読み始めたかを started に残し、resolve するまで待たせる読み込み。
function source() {
  let promise: Promise<string> | undefined;
  let resolve: (value: string) => void = () => {};
  let reject: (error: Error) => void = () => {};

  return {
    started: () => promise !== undefined,
    read: () =>
      (promise ??= new Promise<string>((ok, fail) => {
        resolve = ok;
        reject = fail;
      })),
    resolve: (value: string) => resolve(value),
    reject: (error: Error) => reject(error),
  };
}
type Source = ReturnType<typeof source>;

function Start({ from }: { from: Source }) {
  use(from.read());

  return null;
}

function Show({ from }: { from: Source }) {
  return <p>{use(from.read())}</p>;
}

describe('StartLoading', () => {
  test('隣の部品が待っている間に、子の読み込みを始める', () => {
    const first = source();
    const second = source();
    render(
      <Suspense fallback={<p>読み込み中</p>}>
        <StartLoading>
          <Start from={second} />
        </StartLoading>
        <Show from={first} />
      </Suspense>,
    );
    expect(first.started()).toBe(true);
    expect(second.started()).toBe(true);
    expect(screen.getByText('読み込み中')).toBeDefined();
  });

  test('子を読めなくても、隣の部品を出す', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const first = source();
    const second = source();
    await act(
      async () =>
        void render(
          <Suspense fallback={<p>読み込み中</p>}>
            <StartLoading>
              <Start from={second} />
            </StartLoading>
            <Show from={first} />
          </Suspense>,
        ),
    );
    await act(async () => {
      second.reject(new Error('boom'));
      first.resolve('本文');
    });
    expect(screen.getByText('本文')).toBeDefined();
  });
});
