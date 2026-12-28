import { MantineProvider } from '@mantine/core';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { afterEach, describe, expect, test } from 'vitest';

import '../i18n';
import { ConditionsFields } from './ConditionsFields';
import { emptyConditions, type ConditionsForm } from './form';

afterEach(cleanup);

// renderRange は、20:00 から 60 分の時間帯が 1 行ある条件の欄を描き、今の時間帯を返す関数を返す。
function renderRange() {
  let latest: ConditionsForm['timeRanges'] = [];
  function Form() {
    const [form, setForm] = useState<ConditionsForm>({
      ...emptyConditions(),
      timeRanges: [{ weekdays: [], startMinute: 20 * 60, durationMinutes: 60 }],
    });
    latest = form.timeRanges;

    return (
      <MantineProvider env="test">
        <ConditionsFields
          value={form}
          onChange={(patch) => setForm((current) => ({ ...current, ...patch }))}
          channelTypes={[]}
          services={[]}
        />
      </MantineProvider>
    );
  }
  render(<Form />);

  return () => latest;
}

describe('時間帯の条件', () => {
  test('長さを1文字ずつ消して空にすると、消し残した数字ではなく、既定の長さになる', async () => {
    const user = userEvent.setup();
    const ranges = renderRange();
    const duration = screen.getByDisplayValue<HTMLInputElement>('60分');

    await user.click(duration);
    // 「分」の前にカーソルを置く。
    duration.setSelectionRange(2, 2);
    await user.keyboard('{Backspace}{Backspace}');

    expect(duration.value).toBe('');
    expect(ranges()).toEqual([{ weekdays: [], startMinute: 20 * 60, durationMinutes: 60 }]);
  });

  test('長さを消してから打ち直すと、打ったとおりの長さになる', async () => {
    const user = userEvent.setup();
    const ranges = renderRange();
    const duration = screen.getByDisplayValue('60分');

    await user.clear(duration);
    await user.type(duration, '90');
    await user.tab();

    expect(ranges()).toEqual([{ weekdays: [], startMinute: 20 * 60, durationMinutes: 90 }]);
  });

  test('始まりの時刻の時か分を消している途中は、時刻を 0 時に変えない', () => {
    const ranges = renderRange();
    const start = screen.getByDisplayValue('20:00');

    fireEvent.change(start, { target: { value: '' } });
    expect(ranges()[0]!.startMinute).toBe(20 * 60);

    fireEvent.change(start, { target: { value: '21:30' } });
    expect(ranges()[0]!.startMinute).toBe(21 * 60 + 30);
  });
});
