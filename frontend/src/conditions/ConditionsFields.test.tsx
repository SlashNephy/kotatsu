import { MantineProvider } from '@mantine/core';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, describe, expect, test } from 'vitest';

import i18n from '../i18n';
import { ConditionsFields, KeywordRows, type ServiceOption } from './ConditionsFields';
import { emptyConditions, emptyKeyword, type ConditionsForm } from './form';

afterEach(cleanup);

const channelTypes = [
  { type: 'GR', displayName: '地上波', hasServices: true },
  { type: 'GONE', displayName: '消えた種別', hasServices: false },
];

const services: ServiceOption[] = [
  {
    id: 'live',
    name: '残る局',
    logoUrl: null,
    serviceId: 1,
    channelType: { displayName: '地上波' },
  },
  {
    id: 'gone',
    name: '消えた局',
    logoUrl: null,
    serviceId: 2,
    channelType: { displayName: '消えた種別' },
    gone: true,
  },
];

// optionsOf は、label の欄を開き、出した選択肢の名前を返す。
function optionsOf(label: string): string[] {
  const input = screen
    .getAllByLabelText(label)
    .find((element) => element instanceof HTMLInputElement && element.type !== 'hidden');
  if (input === undefined) {
    throw new Error(`no input for ${label}`);
  }
  fireEvent.click(input);
  const listbox = document.getElementById(input.getAttribute('aria-controls') ?? '');
  if (listbox === null) {
    throw new Error(`no listbox for ${label}`);
  }

  return [...listbox.querySelectorAll('[role=option]')].map((option) => option.textContent);
}

function renderFields(patch: Partial<ConditionsForm>) {
  render(
    <MantineProvider env="test">
      <ConditionsFields
        value={{ ...emptyConditions(), ...patch }}
        onChange={() => {}}
        channelTypes={channelTypes}
        services={services}
      />
    </MantineProvider>,
  );
}

// 上流から消えたサービスと、消えていないサービスを持たない種別は、選んでいるときだけ選択肢に残す (#1973)。
describe('ConditionsFields', () => {
  test.each<{
    name: string;
    patch: Partial<ConditionsForm>;
    wantTypes: string[];
    wantServices: string[];
    wantExcluded: string[];
  }>([
    {
      name: '選んでいなければ、消えた種別とサービスを出さない',
      patch: {},
      wantTypes: ['地上波'],
      wantServices: ['残る局（地上波・1）'],
      wantExcluded: ['残る局（地上波・1）'],
    },
    {
      name: '選んでいれば、印を付けて、選んだ欄にだけ出す',
      patch: { channelTypes: ['GONE'], services: ['gone'] },
      wantTypes: ['地上波', '消えた種別'],
      wantServices: [
        '残る局（地上波・1）',
        i18n.t('rules.goneService', { name: '消えた局（消えた種別・2）' }),
      ],
      wantExcluded: ['残る局（地上波・1）'],
    },
  ])('$name', ({ patch, wantTypes, wantServices, wantExcluded }) => {
    renderFields(patch);

    expect(optionsOf(i18n.t('rules.channelTypes'))).toEqual(wantTypes);
    expect(optionsOf(i18n.t('rules.services'))).toEqual(wantServices);
    expect(optionsOf(i18n.t('rules.excludeServices'))).toEqual(wantExcluded);
  });
});

// KeywordHarness は、キーワードの行を状態に持って描く。
function KeywordHarness({ initial }: { initial: string[] }) {
  const [rows, setRows] = useState(initial.map((text) => ({ ...emptyKeyword(), text })));

  return (
    <MantineProvider env="test">
      <KeywordRows
        label="含めるキーワード"
        description=""
        icon={null}
        rows={rows}
        onChange={setRows}
      />
    </MantineProvider>
  );
}

describe('キーワードの行を足し引きした後のフォーカス (#2548)', () => {
  test('行を足したら、足した行の語の欄へ移す', () => {
    render(<KeywordHarness initial={['語0']} />);
    const add = screen.getByRole('button', { name: 'キーワードを追加' });
    add.focus();

    fireEvent.click(add);

    const inputs = screen.getAllByRole<HTMLInputElement>('textbox', { name: '含めるキーワード' });
    expect(inputs).toHaveLength(2);
    expect(document.activeElement).toBe(inputs[1]);
  });

  test('途中の行を消したら、その位置に来た行の語の欄へ移す', () => {
    render(<KeywordHarness initial={['語0', '語1', '語2']} />);

    fireEvent.click(screen.getAllByRole('button', { name: '削除' })[1]!);

    expect((document.activeElement as HTMLInputElement).value).toBe('語2');
  });

  test('末尾の行を消したら、前の行の語の欄へ移す', () => {
    render(<KeywordHarness initial={['語0', '語1']} />);

    fireEvent.click(screen.getAllByRole('button', { name: '削除' })[1]!);

    expect((document.activeElement as HTMLInputElement).value).toBe('語0');
  });

  test('最後の 1 行を消したら、「キーワードを追加」へ移す', () => {
    render(<KeywordHarness initial={['語0']} />);

    fireEvent.click(screen.getByRole('button', { name: '削除' }));

    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'キーワードを追加' }));
  });
});
