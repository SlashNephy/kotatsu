import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment, renderRoute } from '../../test/route';
import { Route } from './timeshift';

afterEach(cleanup);

// timeshiftResponse は、タイムシフトの画面の応答を作る。enabled は、視聴している間だけ録るかどうか。
function timeshiftResponse(enabled: boolean) {
  return {
    data: {
      services: [],
      timeshiftAvailable: true,
      systemSettings: {
        timeshiftWhileWatching: enabled,
        timeshiftWhileWatchingRetentionSeconds: 3 * 3600,
      },
      timeshiftChannels: [],
    },
  };
}

describe('視聴している間だけ録るかは、変えたらすぐ保存する (#1740)', () => {
  test('切り替えだけを送り、書きかけの保持時間は送らずに残す', async () => {
    let enabled = false;
    const sent: unknown[] = [];
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'timeshiftWhileWatchingMutation') {
        sent.push(variables.input);
        enabled = (variables.input as { timeshiftWhileWatching: boolean }).timeshiftWhileWatching;

        return {
          data: {
            updateSystemSettings: {
              timeshiftWhileWatching: enabled,
              timeshiftWhileWatchingRetentionSeconds: 3 * 3600,
            },
          },
        };
      }

      return timeshiftResponse(enabled);
    });
    await renderRoute(Route, '/admin/timeshift', '/admin/timeshift', environment);
    const toggle = await screen.findByRole('switch', { name: /^ライブ視聴している間だけ録る/ });
    // 保持時間の欄は、サービスを足す欄にもあるので、後ろの、視聴している間の欄を使う。
    const watchingHours = () => screen.getAllByRole('textbox', { name: '保持時間（時間）' }).at(-1);
    const hours = watchingHours();
    if (hours === undefined) {
      throw new Error('no retention field');
    }
    fireEvent.change(hours, { target: { value: '5' } });

    await act(async () => fireEvent.click(toggle));
    await screen.findByRole('status');

    expect(sent).toEqual([{ timeshiftWhileWatching: true }]);
    expect(screen.getByRole('switch', { name: /^ライブ視聴している間だけ録る/ })).toHaveProperty(
      'checked',
      true,
    );
    expect(watchingHours()).toHaveProperty('value', '5');
  });

  test('保存に失敗したら、変える前に戻す', async () => {
    const environment = createTestEnvironment((request) =>
      request.name === 'timeshiftWhileWatchingMutation'
        ? new Error('unavailable')
        : timeshiftResponse(false),
    );
    await renderRoute(Route, '/admin/timeshift', '/admin/timeshift', environment);
    const toggle = await screen.findByRole('switch', { name: /^ライブ視聴している間だけ録る/ });

    await act(async () => fireEvent.click(toggle));
    await screen.findByRole('alert');

    expect(screen.getByRole('switch', { name: /^ライブ視聴している間だけ録る/ })).toHaveProperty(
      'checked',
      false,
    );
  });
});

describe('タイムシフトのディレクトリを設定していないとき (#3066)', () => {
  const service = (id: string, name: string) => ({
    id,
    name,
    logoUrl: null,
    channelType: { displayName: '地上波' },
  });
  const channel = {
    service: service('service-1', 'テスト放送'),
    retentionSeconds: 2 * 3600,
    bufferedFrom: null,
    bufferedUntil: null,
    recording: false,
  };
  const unavailable = (timeshiftChannels: unknown[]) => ({
    data: {
      ...timeshiftResponse(false).data,
      services: [{ ...service('service-2', '別の放送'), serviceId: 2 }],
      timeshiftAvailable: false,
      timeshiftChannels,
    },
  });

  test('前に足したサービスを外せる。足すことと、保持時間を変えることはできない', async () => {
    let channels = [channel];
    const removed: unknown[] = [];
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'timeshiftRemoveMutation') {
        removed.push(variables.serviceId);
        channels = [];

        return { data: { removeTimeshiftChannel: variables.serviceId } };
      }

      return unavailable(channels);
    });
    await renderRoute(Route, '/admin/timeshift', '/admin/timeshift', environment);
    await screen.findByText('テスト放送');

    expect(screen.queryByRole('textbox')).toBeNull();
    expect(screen.queryByRole('switch')).toBeNull();
    expect(screen.queryByRole('button', { name: '追加' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '削除' }));
    const confirm = await screen.findByRole('dialog');
    await act(async () => fireEvent.click(within(confirm).getByRole('button', { name: '削除' })));

    await waitFor(() => expect(screen.queryByText('テスト放送')).toBeNull());
    expect(removed).toEqual(['service-1']);
  });

  test('設定してあれば、保持時間の欄と、サービスを足す欄も出す', async () => {
    const response = unavailable([channel]);
    const environment = createTestEnvironment(() => ({
      data: { ...response.data, timeshiftAvailable: true },
    }));
    await renderRoute(Route, '/admin/timeshift', '/admin/timeshift', environment);
    await screen.findByText('テスト放送');

    // 足してあるサービス、サービスを足す欄、視聴している間の欄の 3 つ。
    expect(screen.getAllByRole('textbox', { name: '保持時間（時間）' })).toHaveLength(3);
    expect(screen.getByRole('button', { name: '追加' })).toBeDefined();
  });

  test('足したサービスがなければ、案内だけを出す', async () => {
    const environment = createTestEnvironment(() => unavailable([]));
    await renderRoute(Route, '/admin/timeshift', '/admin/timeshift', environment);
    await screen.findByRole('status');

    expect(screen.queryByRole('button', { name: '削除' })).toBeNull();
    expect(screen.queryByRole('heading', { name: '録る放送局' })).toBeNull();
  });
});
