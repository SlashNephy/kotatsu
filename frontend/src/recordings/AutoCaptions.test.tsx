import { MantineProvider } from '@mantine/core';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import '../i18n';
import {
  AutoCaptionsFooter,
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

describe('AutoCaptionsFooter', () => {
  const status = (patch: Partial<AutoCaptionsValue>): AutoCaptionsValue => ({
    state: 'NOT_GENERATED',
    generatedAt: null,
    model: null,
    count: 0,
    progress: null,
    ...patch,
  });
  const renderFooter = (value: AutoCaptionsValue, onGenerate?: () => void) =>
    render(
      <MantineProvider env="test">
        <AutoCaptionsFooter status={value} onGenerate={onGenerate} />
      </MantineProvider>,
    );

  test.each([
    {
      name: 'まだ生成していなければ、生成を頼める',
      value: status({}),
      button: '自動字幕を生成する',
    },
    {
      name: '生成したことがあれば、生成し直せる',
      value: status({ state: 'GENERATED', generatedAt, model: 'ggml-model.bin', count: 1 }),
      button: '自動字幕を再生成する',
    },
    {
      // モデルを置いた後も、前に取りやめたジョブの状態が残るため。
      name: 'モデルがなくて取りやめた後も、生成を頼める',
      value: status({ state: 'NOT_CONFIGURED' }),
      button: '自動字幕を生成する',
    },
  ])('$name', ({ value, button }) => {
    const onGenerate = vi.fn();
    renderFooter(value, onGenerate);
    fireEvent.click(screen.getByRole('button', { name: button }));

    expect(onGenerate).toHaveBeenCalledOnce();
  });

  test.each(['QUEUED', 'RUNNING'] as const)('%s の間は、生成を頼ませない', (state) => {
    renderFooter(status({ state }), () => {});

    expect(screen.queryByRole('button')).toBeNull();
  });

  test('視聴者には、状態だけを出す', () => {
    renderFooter(status({}));

    expect(screen.getByRole('status').textContent).toBe('まだ生成していません');
    expect(screen.queryByRole('button')).toBeNull();
  });
});
