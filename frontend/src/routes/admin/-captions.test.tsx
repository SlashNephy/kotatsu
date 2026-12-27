import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import type { Variables } from 'relay-runtime';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createTestEnvironment, renderRoute } from '../../test/route';
import { Route } from './captions';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const md5a = '0123456789abcdef0123456789abcdef';
const md5b = 'fedcba9876543210fedcba9876543210';
const md5c = '11111111111111111111111111111111';
const md5d = '22222222222222222222222222222222';

// serve は、サーバーの外字のテーブルを持ち、保存されたら送った外字を当てる環境を作る。sent は、送った外字の変更。
// 字幕の文を取り出していない録画は pending 本あり、取り出すジョブを入れると、入れた数を返し、どれもジョブを待つ録画になる。
// ジョブは終わらないので、取り出していない録画の数は変わらない。extracted は、入れた回数。
function serve(pending = 0, options: { queued?: number; fail?: boolean } = {}) {
  let table = [{ md5: md5a, text: 'あ' }];
  // collected は、サーバーが集めた未登録の外字 (#2926)。登録したら、一覧から消える。
  let collected = [
    { md5: md5c, occurrences: 3, firstRecordingId: 'UmVjb3JkaW5nOjE=' },
    { md5: md5d, occurrences: 1, firstRecordingId: null },
  ];
  const sent: Variables[] = [];
  let remaining = pending - (options.queued ?? 0);
  let extracted = 0;
  const environment = createTestEnvironment((request, variables) => {
    if (request.name === 'captionsBackfillQuery') {
      return { data: { aribCaptionBackfill: { pending, queued: pending - remaining } } };
    }
    if (request.name === 'captionsBackfillMutation') {
      extracted += 1;
      if (options.fail === true) {
        return new Error('failed');
      }
      const queued = remaining;
      remaining = 0;

      return { data: { extractARIBCaptions: queued } };
    }
    if (request.name === 'captionsCollectedQuery') {
      return {
        data: {
          unknownDrcs: collected.map((glyph) => ({
            ...glyph,
            width: 4,
            height: 4,
            depth: 2,
            pattern: 'EjQ=',
            lastSeenAt: '2026-12-20T00:00:00Z',
          })),
        },
      };
    }
    if (request.name === 'captionsRegisterMutation') {
      const changes = (variables.input as { drcsReplacements: { md5: string; text: string }[] })
        .drcsReplacements;
      sent.push(changes);
      table = [...table, ...changes];
      collected = collected.filter((glyph) => !changes.some((change) => change.md5 === glyph.md5));

      return {
        data: {
          updateSystemSettings: {
            drcsReplacements: table.map((row) => ({ ...row })),
            updatedAt: '2026-11-11T00:00:01Z',
          },
        },
      };
    }
    if (request.name === 'captionsMutation') {
      const changes = (
        variables.input as { drcsReplacements: { md5: string; text: string | null }[] }
      ).drcsReplacements;
      sent.push(changes);
      for (const change of changes) {
        table = table.filter((row) => row.md5 !== change.md5);
        if (change.text !== null) {
          table = [...table, { md5: change.md5, text: change.text }];
        }
      }

      return { data: { updateSystemSettings: { updatedAt: '2026-11-11T00:00:01Z' } } };
    }

    return {
      data: {
        systemSettings: {
          drcsReplacements: table.map((row) => ({ ...row })),
          updatedAt: '2026-11-11T00:00:00Z',
        },
      },
    };
  });

  return { environment, sent, extracted: () => extracted };
}

// confirmRemove は、一覧の最初の「削除」を押し、確認のダイアログで確定する。
async function confirmRemove() {
  await act(async () => fireEvent.click(screen.getAllByRole('button', { name: '削除' })[0]!));
  const dialog = within(screen.getByRole('dialog'));
  await act(async () => fireEvent.click(dialog.getByRole('button', { name: '削除' })));
}

describe('字幕の外字の設定 (#1740)', () => {
  test('置き換える文字は、欄を離れたら、その外字だけを保存する', async () => {
    const { environment, sent } = serve();
    await renderRoute(Route, '/admin/captions', '/admin/captions', environment);
    const text = await screen.findByDisplayValue('あ');

    fireEvent.change(text, { target: { value: 'い' } });
    expect(sent).toEqual([]);
    await act(async () => fireEvent.blur(text));
    await screen.findByRole('status');

    expect(sent).toEqual([[{ md5: md5a, text: 'い' }]]);
  });

  test('長すぎる文字は、理由を出して保存しない', async () => {
    const { environment, sent } = serve();
    await renderRoute(Route, '/admin/captions', '/admin/captions', environment);
    const text = await screen.findByDisplayValue('あ');

    fireEvent.change(text, { target: { value: 'あいうえお' } });
    await act(async () => fireEvent.blur(text));

    expect(
      screen.getByText('空か、4 文字より長くなっています。1〜4 文字で入力してください'),
    ).toBeDefined();
    expect(sent).toEqual([]);
  });

  test('足したらすぐ、消すときは確認してから、その外字だけを保存する', async () => {
    const { environment, sent } = serve();
    await renderRoute(Route, '/admin/captions', '/admin/captions', environment);
    await screen.findByDisplayValue('あ');

    fireEvent.change(screen.getByRole('textbox', { name: 'MD5' }), { target: { value: md5b } });
    fireEvent.change(screen.getAllByRole('textbox', { name: '置き換える文字' })[0]!, {
      target: { value: 'う' },
    });
    await act(async () => fireEvent.click(screen.getByRole('button', { name: '追加' })));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toEqual([{ md5: md5b, text: 'う' }]);

    await confirmRemove();
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]).toEqual([{ md5: md5a, text: null }]);
  });
});

describe('放送の字幕の文の取り出し (#2218)', () => {
  test('取り出していない録画の数を出し、押すとジョブを入れて、入れた数を出す', async () => {
    const { environment, extracted } = serve(3);
    await renderRoute(Route, '/admin/captions', '/admin/captions', environment);
    await screen.findByText('字幕の文を取り出していない録画: 3 本');

    await act(async () =>
      fireEvent.click(screen.getByRole('button', { name: '取り出すジョブを入れる' })),
    );

    await screen.findByText('3 本の録画のジョブを入れました');
    expect(extracted()).toBe(1);
    // ジョブを待っている録画の数を出し、入れるものがなくなったので押せなくなる。
    await screen.findByText(
      '字幕の文を取り出していない録画: 3 本（うち 3 本はジョブを待っています）',
    );
    expect(
      screen.getByRole('button', { name: '取り出すジョブを入れる' }).hasAttribute('disabled'),
    ).toBe(true);
  });

  test('取り出していない録画がなければ、押せない', async () => {
    const { environment } = serve(0);
    await renderRoute(Route, '/admin/captions', '/admin/captions', environment);
    await screen.findByText('字幕の文を取り出していない録画: 0 本');

    expect(
      screen.getByRole('button', { name: '取り出すジョブを入れる' }).hasAttribute('disabled'),
    ).toBe(true);
  });

  test('一部の録画だけがジョブを待っていれば、残りを入れられる', async () => {
    const { environment } = serve(3, { queued: 1 });
    await renderRoute(Route, '/admin/captions', '/admin/captions', environment);
    await screen.findByText(
      '字幕の文を取り出していない録画: 3 本（うち 1 本はジョブを待っています）',
    );

    expect(
      screen.getByRole('button', { name: '取り出すジョブを入れる' }).hasAttribute('disabled'),
    ).toBe(false);
  });

  test('入れられなかったら、理由を出す', async () => {
    const { environment } = serve(2, { fail: true });
    await renderRoute(Route, '/admin/captions', '/admin/captions', environment);
    await screen.findByText('字幕の文を取り出していない録画: 2 本');

    await act(async () =>
      fireEvent.click(screen.getByRole('button', { name: '取り出すジョブを入れる' })),
    );

    expect((await screen.findByRole('alert')).textContent).not.toBe('');
  });
});

describe('集めた未登録の外字 (#2926)', () => {
  test('置き換える文字を書いた外字だけを、まとめて登録し、一覧から消す', async () => {
    const { environment, sent } = serve();
    await renderRoute(Route, '/admin/captions', '/admin/captions', environment);
    await screen.findByAltText(md5c);
    expect(screen.getByRole('link', { name: '録画を開く' })).toBeTruthy();
    const register = screen.getByRole<HTMLButtonElement>('button', { name: /まとめて登録する/ });
    expect(register.disabled).toBe(true);

    // 1 つ目の集めた外字にだけ書く。
    fireEvent.change(
      screen.getByRole('textbox', { name: `MD5 が ${md5c} の外字を置き換える文字` }),
      { target: { value: '★' } },
    );
    expect(
      screen.getByRole<HTMLButtonElement>('button', { name: '書いた 1 個をまとめて登録する' })
        .disabled,
    ).toBe(false);
    await act(async () =>
      fireEvent.click(screen.getByRole('button', { name: '書いた 1 個をまとめて登録する' })),
    );

    await screen.findByText('1 個の外字を登録しました');
    expect(sent).toEqual([[{ md5: md5c, text: '★' }]]);
    await waitFor(() => expect(screen.queryByAltText(md5c)).toBeNull());
    expect(screen.getByAltText(md5d)).toBeTruthy();
  });

  test('長すぎる文字があれば、登録させない', async () => {
    const { environment } = serve();
    await renderRoute(Route, '/admin/captions', '/admin/captions', environment);
    await screen.findByAltText(md5c);
    fireEvent.change(
      screen.getByRole('textbox', { name: `MD5 が ${md5c} の外字を置き換える文字` }),
      { target: { value: 'あいうえお' } },
    );

    expect(
      screen.getByRole<HTMLButtonElement>('button', { name: '書いた 1 個をまとめて登録する' })
        .disabled,
    ).toBe(true);
    expect(
      screen.getByText('空か、4 文字より長くなっています。1〜4 文字で入力してください'),
    ).toBeTruthy();
  });
});
