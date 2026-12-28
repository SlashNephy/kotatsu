import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { commitLocalUpdate } from 'relay-runtime';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment, renderRoute } from '../../test/route';
import { Route } from './services';

afterEach(cleanup);

// servicesResponse は、サービスが 1 つの画面の応答を作る。hidden は、そのサービスの番組表に出さないマーク、sortOrder は並び順の上書き。
// jikkyoChannels は、画面で足した実況のチャンネルの対応 (#1869)。
function servicesResponse(
  hidden: boolean,
  sortOrder: number | null = null,
  jikkyoChannels: { networkId: number; serviceId: number; channelId: string }[] = [],
) {
  return {
    data: {
      channelTypes: [] as {
        type: string;
        displayName: string;
        sortOrder: number;
        enabled: boolean;
      }[],
      services: [
        {
          id: 'U2VydmljZTox',
          networkId: 32736,
          serviceId: 1024,
          name: 'こたつテスト1',
          logoUrl: null,
          hidden,
          sortOrder,
          channelType: { displayName: '地上波' },
        },
      ],
      systemSettings: { animeLinkingEnabled: false, jikkyoChannels },
      animeChannels: [],
    },
  };
}

describe('番組表に出さない印は、変えたらすぐ保存する (#1740)', () => {
  test('印だけを送り、書きかけの並び順は送らずに残す', async () => {
    let hidden = false;
    const sent: unknown[] = [];
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'servicesServiceMutation') {
        sent.push(variables.input);
        hidden = (variables.input as { hidden: boolean }).hidden;

        return {
          data: { updateService: { id: 'U2VydmljZTox', hidden, sortOrder: null } },
        };
      }

      return servicesResponse(hidden);
    });
    await renderRoute(Route, '/admin/services', '/admin/services', environment);
    fireEvent.change(await screen.findByRole('textbox', { name: '並び順' }), {
      target: { value: '5' },
    });

    await act(async () => fireEvent.click(screen.getByRole('switch', { name: '出さない' })));
    await screen.findByRole('status');

    expect(sent).toEqual([{ hidden: true }]);
    expect(screen.getByRole('switch', { name: '出さない' })).toHaveProperty('checked', true);
    expect(screen.getByRole('textbox', { name: '並び順' })).toHaveProperty('value', '5');
  });

  test('保存に失敗したら、変える前に戻す', async () => {
    const environment = createTestEnvironment((request) =>
      request.name === 'servicesServiceMutation'
        ? new Error('unavailable')
        : servicesResponse(false),
    );
    await renderRoute(Route, '/admin/services', '/admin/services', environment);
    const toggle = await screen.findByRole('switch', { name: '出さない' });

    await act(async () => fireEvent.click(toggle));
    await screen.findByRole('alert');

    expect(screen.getByRole('switch', { name: '出さない' })).toHaveProperty('checked', false);
  });

  test('保存した後に、ほかの管理者が戻した値を読み直したら、その値を出す', async () => {
    let hidden = false;
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'servicesServiceMutation') {
        hidden = (variables.input as { hidden: boolean }).hidden;

        return {
          data: { updateService: { id: 'U2VydmljZTox', hidden, sortOrder: null } },
        };
      }

      return servicesResponse(hidden);
    });
    await renderRoute(Route, '/admin/services', '/admin/services', environment);
    await act(async () => fireEvent.click(await screen.findByRole('switch', { name: '出さない' })));
    await screen.findByRole('status');

    act(() =>
      commitLocalUpdate(environment, (store) => {
        store.get('U2VydmljZTox')?.setValue(false, 'hidden');
      }),
    );

    expect(screen.getByRole('switch', { name: '出さない' })).toHaveProperty('checked', false);
  });
});

describe('サービスの並び順は、保存のボタンでまとめて保存する', () => {
  // open は、並び順が 3 のサービスの画面を開き、送った並び順の変更を sent に積む。
  async function open() {
    const sent: unknown[] = [];
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'servicesServiceMutation') {
        sent.push(variables.input);

        return { data: { updateService: { id: 'U2VydmljZTox', hidden: false, sortOrder: 3 } } };
      }
      return servicesResponse(false, 3);
    });
    await renderRoute(Route, '/admin/services', '/admin/services', environment);
    const order = await screen.findByRole('textbox', { name: '並び順' });
    const actions = within(screen.getByRole('group', { name: '放送局の表示' }));

    return { sent, order, actions };
  }

  test.each([
    { name: '数を入れたら、その並び順を送る', value: '5', want: { sortOrder: 5 } },
    { name: '空にしたら、上書きを消す', value: '', want: { resetSortOrder: true } },
  ])('$name', async ({ value, want }) => {
    const { sent, order, actions } = await open();
    fireEvent.change(order, { target: { value } });
    await act(async () => fireEvent.blur(order));
    expect(sent).toEqual([]);

    await act(async () => fireEvent.click(actions.getByRole('button', { name: '保存' })));
    await screen.findByRole('status');

    expect(sent).toEqual([want]);
  });

  test.each([
    { name: '変えていなければ、保存できない', value: '3' },
    { name: '範囲の外なら、保存できない', value: '10001' },
  ])('$name', async ({ value }) => {
    const { order, actions } = await open();

    fireEvent.change(order, { target: { value } });

    expect(actions.getByRole('button', { name: '保存' })).toHaveProperty('disabled', true);
  });
});

describe('放送波の表示名と並び順は、保存のボタンでまとめて保存する', () => {
  test('欄を離れても送らず、保存で種別ごとに 1 回送る', async () => {
    const sent: unknown[] = [];
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'servicesChannelTypeMutation') {
        sent.push(variables);

        return { data: { updateChannelType: { type: 'GR', displayName: 'テレビ', sortOrder: 5 } } };
      }
      const response = servicesResponse(false);
      response.data.channelTypes = [
        { type: 'GR', displayName: '地上波', sortOrder: 10, enabled: true },
      ];

      return response;
    });
    await renderRoute(Route, '/admin/services', '/admin/services', environment);
    const row = within(await screen.findByRole('group', { name: '放送波の表示' }));
    const name = await screen.findByRole('textbox', { name: /^表示名/ });
    const order = screen.getAllByRole('textbox', { name: '並び順' })[0]!;

    fireEvent.change(name, { target: { value: ' テレビ ' } });
    await act(async () => fireEvent.blur(name));
    fireEvent.change(order, { target: { value: '5' } });
    await act(async () => fireEvent.blur(order));
    expect(sent).toEqual([]);

    await act(async () => fireEvent.click(row.getByRole('button', { name: '保存' })));
    await screen.findByRole('status');

    expect(sent).toEqual([{ type: 'GR', input: { displayName: 'テレビ', sortOrder: 5 } }]);
  });

  test('保存した後、読み直すまで、保存する前の値に戻さない', async () => {
    let saved = 10;
    let release: (() => void) | undefined;
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'servicesChannelTypeMutation') {
        saved = (variables.input as { sortOrder: number }).sortOrder;

        return {
          data: { updateChannelType: { type: 'GR', displayName: '地上波', sortOrder: saved } },
        };
      }
      const response = servicesResponse(false);
      response.data.channelTypes = [
        { type: 'GR', displayName: '地上波', sortOrder: saved, enabled: true },
      ];
      if (saved === 10) {
        return response;
      }

      // 保存した後の読み直しは、release を呼ぶまで返さない。
      return new Promise((resolve) => {
        release = () => resolve(response);
      });
    });
    await renderRoute(Route, '/admin/services', '/admin/services', environment);
    const row = within(await screen.findByRole('group', { name: '放送波の表示' }));
    const order = screen.getAllByRole('textbox', { name: '並び順' })[0]!;
    fireEvent.change(order, { target: { value: '5' } });

    await act(async () => fireEvent.click(row.getByRole('button', { name: '保存' })));
    await waitFor(() => expect(release).toBeDefined());

    expect(screen.getAllByRole('textbox', { name: '並び順' })[0]).toHaveProperty('value', '5');

    await act(async () => release?.());
    await screen.findByRole('status');

    expect(screen.getAllByRole('textbox', { name: '並び順' })[0]).toHaveProperty('value', '5');
  });

  test('保存の途中は押せず、途中で打った値は、保存した後も残す', async () => {
    const saved: Record<string, number> = { GR: 10, BS: 20 };
    let release: (() => void) | undefined;
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'servicesChannelTypeMutation') {
        const { type, input } = variables as { type: string; input: { sortOrder: number } };
        saved[type] = input.sortOrder;

        return {
          data: { updateChannelType: { type, displayName: type, sortOrder: input.sortOrder } },
        };
      }
      const response = servicesResponse(false);
      response.data.channelTypes = [
        { type: 'GR', displayName: 'GR', sortOrder: saved.GR!, enabled: true },
        { type: 'BS', displayName: 'BS', sortOrder: saved.BS!, enabled: true },
      ];
      if (saved.GR === 10) {
        return response;
      }

      // 保存した後の読み直しは、release を呼ぶまで返さない。
      return new Promise((resolve) => {
        release = () => resolve(response);
      });
    });
    await renderRoute(Route, '/admin/services', '/admin/services', environment);
    const row = within(await screen.findByRole('group', { name: '放送波の表示' }));
    const orders = () => screen.getAllByRole('textbox', { name: '並び順' });
    fireEvent.change(orders()[0]!, { target: { value: '5' } });

    await act(async () => fireEvent.click(row.getByRole('button', { name: '保存' })));
    await waitFor(() => expect(release).toBeDefined());
    expect(row.getByRole('button', { name: '保存' })).toHaveProperty('disabled', true);
    fireEvent.change(orders()[1]!, { target: { value: '7' } });
    await act(async () => release?.());
    await screen.findByRole('status');

    expect(orders()[1]).toHaveProperty('value', '7');
    expect(row.getByRole('button', { name: '保存' })).toHaveProperty('disabled', false);
  });

  test('表示名が空なら、理由を出して保存できない', async () => {
    const environment = createTestEnvironment(() => {
      const response = servicesResponse(false);
      response.data.channelTypes = [
        { type: 'GR', displayName: '地上波', sortOrder: 10, enabled: true },
      ];

      return response;
    });
    await renderRoute(Route, '/admin/services', '/admin/services', environment);
    const row = within(await screen.findByRole('group', { name: '放送波の表示' }));

    fireEvent.change(await screen.findByRole('textbox', { name: /^表示名/ }), {
      target: { value: ' ' },
    });

    expect(row.getByRole('button', { name: '保存' })).toHaveProperty('disabled', true);
    expect(screen.getByText('空のままでは保存できません。値を入力してください')).toBeTruthy();
  });
});

describe('ニコニコ実況のチャンネル (#1869)', () => {
  test.each([
    { name: '入れたチャンネルを、サービスの組で送る', saved: [], value: 'jk8', want: 'jk8' },
    {
      name: '空にすると、対応を消す (null を送る)',
      saved: [{ networkId: 32736, serviceId: 1024, channelId: 'jk8' }],
      value: '',
      want: null,
    },
  ])('$name', async ({ saved, value, want }) => {
    const sent: unknown[] = [];
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'servicesJikkyoChannelMutation') {
        sent.push(variables.input);

        return { data: { updateSystemSettings: { jikkyoChannels: [] } } };
      }

      return servicesResponse(false, null, saved);
    });
    await renderRoute(Route, '/admin/services', '/admin/services', environment);
    const channel = await screen.findByRole('textbox', { name: '実況のチャンネル（jk1など）' });
    fireEvent.change(channel, { target: { value } });

    await act(async () => fireEvent.blur(channel));
    await screen.findByRole('status');

    expect(sent).toEqual([
      { jikkyoChannels: [{ networkId: 32736, serviceId: 1024, channelId: want }] },
    ]);
  });

  test('jk と数字でなければ、理由を出して保存しない', async () => {
    const sent: unknown[] = [];
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'servicesJikkyoChannelMutation') {
        sent.push(variables.input);
      }

      return servicesResponse(false);
    });
    await renderRoute(Route, '/admin/services', '/admin/services', environment);
    const channel = await screen.findByRole('textbox', { name: '実況のチャンネル（jk1など）' });
    fireEvent.change(channel, { target: { value: '101' } });

    await act(async () => fireEvent.blur(channel));

    expect(sent).toEqual([]);
    expect(channel.getAttribute('aria-invalid')).toBe('true');
  });
});

describe('放送波を使うかどうかは、変えたらすぐ保存する', () => {
  test('切り替えると、使うかどうかだけを送り、読み直した値を出す', async () => {
    let enabled = true;
    const sent: unknown[] = [];
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'servicesChannelTypeMutation') {
        sent.push({ type: variables.type, input: variables.input });
        enabled = (variables.input as { enabled: boolean }).enabled;

        return {
          data: { updateChannelType: { type: 'BS', displayName: 'BS', sortOrder: 1, enabled } },
        };
      }
      const response = servicesResponse(false);

      return {
        data: {
          ...response.data,
          channelTypes: [{ type: 'BS', displayName: 'BS', sortOrder: 1, enabled }],
        },
      };
    });
    await renderRoute(Route, '/admin/services', '/admin/services', environment);

    await act(async () =>
      fireEvent.click(await screen.findByRole('switch', { name: 'BS を使う' })),
    );
    await screen.findByRole('status');

    expect(sent).toEqual([{ type: 'BS', input: { enabled: false } }]);
    await waitFor(() =>
      expect(screen.getByRole('switch', { name: 'BS を使う' })).toHaveProperty('checked', false),
    );
  });
});
