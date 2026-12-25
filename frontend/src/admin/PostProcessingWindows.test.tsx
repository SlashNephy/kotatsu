import { MantineProvider } from '@mantine/core';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import '../i18n';
import { PostProcessingWindows, type PostProcessingWindowChange } from './PostProcessingWindows';

afterEach(cleanup);

// renderWindow は、エンコードの時間帯を 01:00 から 06:00 にした画面を出し、始まりと終わりの欄を返す。
function renderWindow() {
  const onSave = vi.fn<(change: PostProcessingWindowChange) => Promise<boolean>>(() =>
    Promise.resolve(true),
  );
  render(
    <MantineProvider env="test">
      <PostProcessingWindows
        windows={[{ kind: 'TRANSCODE', start: '01:00', end: '06:00' }]}
        onSave={onSave}
      />
    </MantineProvider>,
  );
  const [start, end] = document.querySelectorAll<HTMLInputElement>('input[type="time"]');
  if (start === undefined || end === undefined) {
    throw new Error('no time inputs');
  }

  return { start, end, onSave };
}

describe('PostProcessingWindows', () => {
  test.each([
    {
      name: '時刻を変えて欄の外へ移ったら保存する',
      start: '02:00',
      end: '07:00',
      shown: ['02:00', '07:00'],
      saved: { start: '02:00', end: '07:00' },
    },
    {
      name: '空にしたまま欄の外へ移ったら、保存してある時刻に戻す',
      start: '',
      end: '06:00',
      shown: ['01:00', '06:00'],
      saved: null,
    },
    {
      name: '両方を空にしても、保存してある時刻に戻す',
      start: '',
      end: '',
      shown: ['01:00', '06:00'],
      saved: null,
    },
    {
      name: '片方を空にし、もう片方を変えたら、変えたほうだけを保存する',
      start: '',
      end: '07:00',
      shown: ['01:00', '07:00'],
      saved: { start: '01:00', end: '07:00' },
    },
    {
      name: '戻した時刻と同じになったら保存しない',
      start: '',
      end: '01:00',
      shown: ['01:00', '01:00'],
      saved: null,
    },
  ])('$name', ({ start: nextStart, end: nextEnd, shown, saved }) => {
    const { start, end, onSave } = renderWindow();

    fireEvent.change(start, { target: { value: nextStart } });
    fireEvent.change(end, { target: { value: nextEnd } });
    fireEvent.blur(end);

    expect([start.value, end.value]).toEqual(shown);
    if (saved === null) {
      expect(onSave).not.toHaveBeenCalled();
    } else {
      expect(onSave).toHaveBeenCalledExactlyOnceWith({ kind: 'TRANSCODE', ...saved });
    }
  });

  test('始まりと終わりが同じなら、保存せずに理由を出す', () => {
    const { start, end, onSave } = renderWindow();

    fireEvent.change(end, { target: { value: start.value } });
    fireEvent.blur(end);

    expect(onSave).not.toHaveBeenCalled();
    expect(screen.getByText(/同じ/)).toBeTruthy();
  });
});
