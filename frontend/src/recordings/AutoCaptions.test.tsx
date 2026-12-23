import { MantineProvider, Menu } from '@mantine/core';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import '../i18n';
import {
  AutoCaptionsHeader,
  AutoCaptionsMenuItem,
  AutoCaptionsStatus,
  autoCaptionsActive,
  type AutoCaptionsValue,
} from './AutoCaptions';

afterEach(cleanup);

function renderStatus(status: AutoCaptionsValue) {
  render(
    <MantineProvider env="test">
      <AutoCaptionsStatus status={status} />
    </MantineProvider>,
  );

  return screen.getByRole('status').textContent;
}

const generatedAt = '2026-11-16T10:30:00+09:00';

describe('AutoCaptionsStatus', () => {
  test.each<{ name: string; status: AutoCaptionsValue; want: string[]; notWant?: string[] }>([
    {
      name: '生成し終えたら、字幕の数とモデルを出し、再生画面で選べると添える',
      status: {
        state: 'GENERATED',
        generatedAt,
        model: 'ggml-model.bin',
        count: 120,
        progress: null,
      },
      want: [
        '120件の字幕を生成しました',
        '11/16 10:30にggml-model.binで生成しました',
        '再生画面の設定で「自動生成」を選ぶと出ます',
      ],
    },
    {
      name: '台詞がなければ、字幕がないと出す',
      status: {
        state: 'GENERATED',
        generatedAt,
        model: 'ggml-model.bin',
        count: 0,
        progress: null,
      },
      want: ['台詞が見つからず、字幕はありません'],
      notWant: ['再生画面の設定'],
    },
    {
      name: '生成している間は、進み具合を出し、前に生成した字幕を使っていると添える',
      status: {
        state: 'RUNNING',
        generatedAt,
        model: 'ggml-model.bin',
        count: 30,
        progress: { ratio: 0.5, remainingSeconds: 600 },
      },
      want: [
        '音声から字幕を生成しています',
        '50%',
        'いまは、11/16 10:30に生成した字幕（30件）を使っています',
      ],
    },
    {
      name: 'モデルが置かれていなければ、管理者が置くと生成できると出す',
      status: { state: 'NOT_CONFIGURED', generatedAt: null, model: null, count: 0, progress: null },
      want: ['字幕を生成するモデルが、サーバーに置かれていません'],
      notWant: ['docs/setup.md'],
    },
    {
      name: '失敗したら、ジョブの画面で確かめられると出す',
      status: { state: 'FAILED', generatedAt: null, model: null, count: 0, progress: null },
      want: ['生成できませんでした'],
    },
    {
      name: '生成していなければ、まだと出す',
      status: { state: 'NOT_GENERATED', generatedAt: null, model: null, count: 0, progress: null },
      want: ['まだ生成していません'],
    },
  ])('$name', ({ status, want, notWant }) => {
    const text = renderStatus(status);

    for (const part of want) {
      expect(text).toContain(part);
    }
    for (const part of notWant ?? []) {
      expect(text).not.toContain(part);
    }
  });
});

describe('AutoCaptionsStatus のモデルを置く画面へのリンク', () => {
  test.each<{ name: string; state: AutoCaptionsValue['state']; link: boolean; want: boolean }>([
    {
      name: '置かれていなければ、渡されたリンクを出す',
      state: 'NOT_CONFIGURED',
      link: true,
      want: true,
    },
    {
      name: '管理者でなければ、リンクを出さない',
      state: 'NOT_CONFIGURED',
      link: false,
      want: false,
    },
    { name: '置かれていれば、リンクを出さない', state: 'FAILED', link: true, want: false },
  ])('$name', ({ state, link, want }) => {
    render(
      <MantineProvider env="test">
        <AutoCaptionsStatus
          status={{ state, generatedAt: null, model: null, count: 0, progress: null }}
          settingsLink={link && <a href="/admin/recording#caption-models">モデルを置く</a>}
        />
      </MantineProvider>,
    );

    expect(screen.queryByRole('link', { name: 'モデルを置く' }) !== null).toBe(want);
  });
});

describe('autoCaptionsActive', () => {
  test.each<{ state: AutoCaptionsValue['state']; want: boolean }>([
    { state: 'QUEUED', want: true },
    { state: 'RUNNING', want: true },
    { state: 'GENERATED', want: false },
    { state: 'FAILED', want: false },
    { state: 'NOT_CONFIGURED', want: false },
    { state: 'NOT_GENERATED', want: false },
  ])('$state なら $want', ({ state, want }) => {
    expect(autoCaptionsActive(state)).toBe(want);
  });
});

describe('AutoCaptionsHeader', () => {
  const status = (patch: Partial<AutoCaptionsValue>): AutoCaptionsValue => ({
    state: 'NOT_GENERATED',
    generatedAt: null,
    model: null,
    count: 0,
    progress: null,
    ...patch,
  });
  const renderHeader = (value: AutoCaptionsValue, onGenerate: (() => void) | null) =>
    render(
      <MantineProvider env="test">
        <AutoCaptionsHeader
          control={{ status: value, onGenerate, requesting: false, failed: false }}
        />
      </MantineProvider>,
    );

  test.each([
    {
      name: 'まだ生成していなければ、メニューから生成を頼める',
      value: status({}),
      item: '自動字幕を生成する',
    },
    {
      name: '生成したことがあれば、メニューから生成し直せる',
      value: status({ state: 'GENERATED', generatedAt, model: 'ggml-model.bin', count: 1 }),
      item: '自動字幕を再生成する',
    },
    {
      // モデルを置いた後も、前に取りやめたジョブの状態が残るため。
      name: 'モデルがなくて取りやめた後も、生成を頼める',
      value: status({ state: 'NOT_CONFIGURED' }),
      item: '自動字幕を生成する',
    },
  ])('$name', async ({ value, item }) => {
    const onGenerate = vi.fn();
    renderHeader(value, onGenerate);
    fireEvent.click(screen.getByRole('button', { name: '自動生成の字幕のほかの操作' }));
    fireEvent.click(await screen.findByRole('menuitem', { name: item }));

    expect(onGenerate).toHaveBeenCalledOnce();
  });

  test.each(['QUEUED', 'RUNNING'] as const)('%s の間は、メニューを出さない', (state) => {
    renderHeader(status({ state }), () => {});

    expect(screen.queryByRole('button')).toBeNull();
  });

  test('視聴者ロールのユーザーには、状態だけを出す', () => {
    renderHeader(status({}), null);

    expect(screen.getByRole('status').textContent).toBe('まだ生成していません');
    expect(screen.queryByRole('button')).toBeNull();
  });
});

describe('AutoCaptionsMenuItem', () => {
  test.each([
    { state: 'QUEUED' as const, label: '生成を待っています' },
    { state: 'RUNNING' as const, label: '音声から字幕を生成しています' },
  ])('$state の間は、その様子を押せない項目で出す', ({ state, label }) => {
    const onGenerate = vi.fn();
    render(
      <MantineProvider env="test">
        <Menu opened>
          <Menu.Dropdown>
            <AutoCaptionsMenuItem
              control={{
                status: { state, generatedAt: null, model: null, count: 0, progress: null },
                onGenerate,
                requesting: false,
                failed: false,
              }}
            />
          </Menu.Dropdown>
        </Menu>
      </MantineProvider>,
    );
    const item = screen.getByRole('menuitem', { name: label });
    fireEvent.click(item);

    expect(item).toHaveProperty('disabled', true);
    expect(onGenerate).not.toHaveBeenCalled();
  });
});
