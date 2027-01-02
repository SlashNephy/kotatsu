import { cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import type { GraphQLResponse } from 'relay-runtime';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment, renderWithRouter } from '../test/route';
import { AlternativeBroadcasts, RerecordableBroadcasts } from './AlternativeBroadcasts';

afterEach(() => {
  cleanup();
});

// broadcast は、別の放送 1 件。worsened は、予約すると全体を録れなくなる予約の名前。
function broadcast(id: string, name: string, state: string | null, worsened: string[] = []) {
  return {
    program: {
      id: `Program:${id}`,
      name,
      startAt: '2026-11-20T12:00:00Z',
      service: { id: `Service:${id}`, name: 'こたつテスト2', logoUrl: null },
      reservation: null as { id: string; enabled: boolean } | null,
    },
    forecast:
      state === null
        ? null
        : {
            state,
            worsened: worsened.map((title, i) => ({ id: `Reservation:${id}-${i}`, name: title })),
          },
  };
}

type Broadcast = ReturnType<typeof broadcast>;

// reservation は、予約したときに返る予約。
const reservation = {
  id: 'Reservation:9',
  enabled: true,
  kind: 'PROGRAM',
  assignment: {
    id: 'Assignment:9',
    state: 'OK',
    plannedStartAt: null,
    plannedEndAt: null,
    peers: [],
  },
  rules: [],
};

// render は、別の放送の一覧を broadcasts で描く。broadcasts が Error なら読み込みを失敗させ、undefined なら応答を返さない。
// 予約の操作には reserve の応答を返す。
async function render(
  broadcasts: Broadcast[] | Error | undefined,
  canEdit = true,
  reserve?: GraphQLResponse | Error,
) {
  const environment = createTestEnvironment((request) =>
    request.name === 'AlternativeBroadcastsReserveMutation'
      ? reserve
      : Array.isArray(broadcasts)
        ? { data: { alternativeBroadcasts: broadcasts } }
        : broadcasts,
  );
  await renderWithRouter(
    <>
      <p>元の予約</p>
      <AlternativeBroadcasts programId="Program:1" canEdit={canEdit} />
    </>,
    environment,
  );
  await screen.findByText('元の予約');
}

describe('同じエピソードの別の放送 (#3275)', () => {
  test('録れない見込みと、予約すると全体を録れなくなる予約を添える', async () => {
    await render([
      broadcast('2', '灯台の地図 #2', 'OK'),
      broadcast('3', '灯台の地図 再放送', 'CONFLICT'),
      broadcast('4', '灯台の地図 深夜', 'OK', ['夜のニュース', '']),
    ]);

    expect(screen.getAllByRole('button', { name: /を録画予約$/ })).toHaveLength(3);
    expect(screen.queryByText('録画できる見込み')).toBeNull();
    expect(screen.getAllByText('チューナー不足で録画できない')).toHaveLength(1);
    expect(
      screen.getByText(
        '予約すると、「夜のニュース」、「（名前なし）」の全体を録画できなくなる見込みです',
      ),
    ).toBeTruthy();
  });

  test('予約すると、録画予約済みにする', async () => {
    await render([broadcast('2', '灯台の地図 #2', 'OK')], true, {
      data: { createProgramReservation: reservation },
    });
    fireEvent.click(screen.getByRole('button', { name: '灯台の地図 #2を録画予約' }));

    expect(await screen.findByText('録画予約済み')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /を録画予約$/ })).toBeNull();
  });

  test('予約できなければ、失敗を出してもう一度押せる', async () => {
    await render([broadcast('2', '灯台の地図 #2', 'OK')], true, new Error('failed'));
    fireEvent.click(screen.getByRole('button', { name: '灯台の地図 #2を録画予約' }));

    expect(await screen.findByRole('alert')).toBeTruthy();
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: '灯台の地図 #2を録画予約' }).hasAttribute('disabled'),
      ).toBe(false),
    );
  });

  test('無効にした予約のある放送は、見込みを出さずに予約できる', async () => {
    const disabled = broadcast('2', '灯台の地図 #2', null);
    disabled.program.reservation = { id: 'Reservation:2', enabled: false };
    await render([disabled]);

    expect(screen.getByRole('button', { name: '灯台の地図 #2を録画予約' })).toBeTruthy();
    expect(screen.queryByText('録画予約済み')).toBeNull();
  });

  test('視聴者ロールのユーザーには、予約のボタンを出さない', async () => {
    await render([broadcast('2', '灯台の地図 #2', 'OK')], false);

    expect(screen.getByText('灯台の地図 #2')).toBeTruthy();
    expect(screen.queryByRole('button')).toBeNull();
  });

  test('予約済みの放送には、予約のボタンを出さない', async () => {
    const reserved = broadcast('2', '灯台の地図 #2', 'OK');
    reserved.program.reservation = { id: 'Reservation:2', enabled: true };
    await render([reserved]);

    expect(screen.getByText('録画予約済み')).toBeTruthy();
    expect(screen.queryByRole('button')).toBeNull();
  });

  test('読み込む間は、周りの内容を出したまま、ここだけを出さない', async () => {
    await render(undefined);

    expect(screen.getByText('元の予約')).toBeTruthy();
    expect(screen.queryByText('別の放送')).toBeNull();
  });

  test('読み込みに失敗しても、周りの内容を出したまま、ここだけを出さない', async () => {
    await render(new Error('failed'));

    expect(screen.getByText('元の予約')).toBeTruthy();
    expect(screen.queryByText('別の放送')).toBeNull();
  });

  test('別の放送がなければ、見出しも出さない', async () => {
    await render([]);

    expect(screen.queryByText('別の放送')).toBeNull();
  });
});

describe('録画を録り直せる放送 (#3275)', () => {
  // renderRecording は、録画を録り直せる放送の一覧を broadcasts で描く。
  async function renderRecording(broadcasts: Broadcast[]) {
    await renderWithRouter(
      <>
        <p>元の録画</p>
        <RerecordableBroadcasts recordingId="Recording:1" canEdit />
      </>,
      createTestEnvironment(() => ({
        data: {
          node: {
            __typename: 'Recording',
            id: 'Recording:1',
            alternativeBroadcasts: broadcasts,
          },
        },
      })),
    );
    await screen.findByText('元の録画');
  }

  test('放送を並べ、予約できるようにする', async () => {
    await renderRecording([broadcast('2', '灯台の地図 #2', 'OK')]);

    expect(screen.getByRole('region', { name: '録り直せる放送' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '灯台の地図 #2を録画予約' })).toBeTruthy();
  });

  test('放送がなければ、見出しも出さない', async () => {
    await renderRecording([]);

    expect(screen.queryByText('録り直せる放送')).toBeNull();
  });
});
