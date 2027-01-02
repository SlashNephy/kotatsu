import { createFileRoute } from '@tanstack/react-router';
import { cleanup, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { readableParams } from '../../../futon/readableId';
import { createDemoEnvironment, renderRoute, renderRoutes } from '../../../test/route';
import { Route } from './$serviceId';

afterEach(cleanup);

// at は、再生を始める放送の時刻。番組と録画の始まりの 125 秒後。
const at = '2026-11-11T12:02:05.5Z';
const url = `/play/at/1024?at=${encodeURIComponent(at)}`;
const recordedFrom = '2026-11-11T12:00:00Z';

const recording = (gaps: { from: string; to: string; removedSeconds: number }[]) => ({
  recording: {
    __typename: 'Recording',
    id: 'UmVjb3JkaW5nOjAxYTJjZjc2LThmODctN2FkZC1hYjg1LWQ3MWFlODhlZmQ2ZQ',
    recordedFrom,
    gaps,
  },
  timeshiftProgram: null,
});

// 移る先の画面は、URL だけを見るので、プレイヤーを描かないルートに置き換える。
const recordingRoute = createFileRoute('/play/recording/$recordingId')({
  params: readableParams('recordingId', 'Recording'),
  component: () => null,
});
const timeshiftRoute = createFileRoute('/play/timeshift/$serviceId')({
  params: readableParams('serviceId', 'Service'),
  component: () => null,
});

describe('PlayAtPage', () => {
  test.each([
    {
      name: '録画があれば、録画をその位置から再生する',
      playback: recording([]),
      want: '/play/recording/01a2cf76-8f87-7add-ab85-d71ae88efd6e?t=125',
    },
    {
      name: '録画の途切れた分は、再生する位置から詰める',
      playback: recording([
        { from: '2026-11-11T12:01:00Z', to: '2026-11-11T12:01:30Z', removedSeconds: 30 },
      ]),
      want: '/play/recording/01a2cf76-8f87-7add-ab85-d71ae88efd6e?t=95',
    },
    {
      name: 'バッファだけにあれば、今の番組の始まりからの秒で再生する',
      playback: {
        recording: null,
        timeshiftProgram: { __typename: 'TimeshiftProgram', startAt: '2026-11-11T12:01:00Z' },
      },
      want: '/play/timeshift/1024?program=2026-11-11T12%3A01%3A00Z&t=65',
    },
  ])('$name', async ({ playback, want }) => {
    const environment = createDemoEnvironment({ broadcastPlayback: () => playback });
    const { router } = await renderRoutes(
      [
        [Route, '/play/at/$serviceId'],
        [recordingRoute, '/play/recording/$recordingId'],
        [timeshiftRoute, '/play/timeshift/$serviceId'],
      ],
      url,
      environment,
    );

    await waitFor(() => expect(router.state.location.href).toBe(want));
    expect(router.history.length, '「戻る」で、また移る画面に戻らない').toBe(1);
  });

  test.each([
    { name: 'どこにも残っていない', target: url, want: 'この場面は再生できません' },
    { name: '時刻を読めない', target: '/play/at/1024?at=x', want: '再生する時刻を読めません' },
    {
      name: '時刻がなく日付だけの',
      target: '/play/at/1024?at=2026-11-11',
      want: '再生する時刻を読めません',
    },
  ])('$name とき、理由と、ほかの場面へのリンクを示す', async ({ target, want }) => {
    const { router } = await renderRoute(
      Route,
      '/play/at/$serviceId',
      target,
      createDemoEnvironment(),
    );

    expect(await screen.findByText(want)).toBeTruthy();
    expect(
      screen.getByRole('link', { name: '字幕キーワードの場面を見る' }).getAttribute('href'),
    ).toBe('/caption-keywords');
    expect(router.state.location.pathname).toBe('/play/at/1024');
  });
});
