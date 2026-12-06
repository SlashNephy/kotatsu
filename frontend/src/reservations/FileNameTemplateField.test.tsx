import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment, renderWithRouter, type Respond } from '../test/route';
import { FileNameTemplateField } from './FileNameTemplateField';

afterEach(() => {
  cleanup();
});

function Field({
  error,
  fallback,
  disabled,
}: {
  error?: string;
  fallback?: string;
  disabled?: boolean;
}) {
  const [value, setValue] = useState('');

  return (
    <FileNameTemplateField
      label="ファイル名のテンプレート"
      value={value}
      onChange={setValue}
      error={error}
      fallback={fallback}
      disabled={disabled}
    />
  );
}

// wait は、入力が止まってからプレビューを取るまでの時間 (400ms) を待つ。
const wait = () => act(() => new Promise((resolve) => setTimeout(resolve, 500)));

// typeTemplate は、プレビューの問い合わせに preview で応える環境で欄を描き、template を入れてプレビューを取るまで待つ。
async function typeTemplate(preview: Respond, template: string, error?: string) {
  const environment = createTestEnvironment((request, variables) =>
    request.name === 'FileNameTemplateFieldPreviewQuery' ? preview(request, variables) : undefined,
  );
  await renderWithRouter(<Field error={error} />, environment);
  const input = screen.getByRole('textbox', { name: 'ファイル名のテンプレート' });
  fireEvent.change(input, { target: { value: template } });
  await wait();

  return input;
}

// description は、入力の aria-describedby が指す要素の文をつないで返す。
function description(input: HTMLElement): string {
  return (input.getAttribute('aria-describedby') ?? '')
    .split(' ')
    .map((id) => document.getElementById(id)?.textContent ?? '')
    .join(' ');
}

const invalid: Respond = () => ({
  data: { previewFileName: { fileName: null, error: '1: unclosed action' } },
});

describe('テンプレートの誤りを入力に結び付ける (#2552)', () => {
  test('構文の誤りは、入力を不正とし、理由を説明として結び付ける', async () => {
    const input = await typeTemplate(invalid, '{{');

    expect(input.getAttribute('aria-invalid')).toBe('true');
    expect(description(input)).toContain('テンプレートが正しくありません: 1: unclosed action');
  });

  test('通信の失敗は、入力を不正とせず、テンプレートの誤りとも出さない', async () => {
    const input = await typeTemplate(() => new Error('network'), '{{.Name}}');

    expect(input.getAttribute('aria-invalid')).not.toBe('true');
    expect(screen.getByText('ファイル名の例を求められませんでした')).toBeTruthy();
    expect(screen.queryByText(/テンプレートが正しくありません/)).toBeNull();
  });

  test('保存できない理由があれば、プレビューの誤りより先に出す', async () => {
    const input = await typeTemplate(invalid, '{{', '保存できませんでした');

    expect(input.getAttribute('aria-invalid')).toBe('true');
    expect(description(input)).toContain('保存できませんでした');
    expect(screen.queryByText(/テンプレートが正しくありません/)).toBeNull();
  });

  test('正しいテンプレートでは、入力を不正とせず、ファイル名の例を出す', async () => {
    const input = await typeTemplate(
      () => ({ data: { previewFileName: { fileName: 'x.m2ts', error: null } } }),
      '{{.Name}}',
    );

    expect(input.getAttribute('aria-invalid')).not.toBe('true');
    expect(screen.getByText('x.m2ts')).toBeTruthy();
  });

  test('誤りを正しい値に直すか空にすると、入力を不正としない', async () => {
    const input = await typeTemplate(
      (_, variables) =>
        variables.template === '{{'
          ? invalid(_, variables)
          : { data: { previewFileName: { fileName: 'x.m2ts', error: null } } },
      '{{',
    );
    expect(input.getAttribute('aria-invalid')).toBe('true');

    fireEvent.change(input, { target: { value: '{{.Name}}' } });
    await wait();
    expect(input.getAttribute('aria-invalid')).not.toBe('true');
    expect(description(input)).not.toContain('テンプレートが正しくありません');

    fireEvent.change(input, { target: { value: '{{' } });
    await wait();
    fireEvent.change(input, { target: { value: '' } });
    await wait();
    expect(input.getAttribute('aria-invalid')).not.toBe('true');
  });
});

describe('空のときに当てはめる既定値の誤り (#2552)', () => {
  test('入力を不正とせず、欄の下に出す。打ち始めても、既定値の誤りで入力を不正としない', async () => {
    const environment = createTestEnvironment((request, variables) => {
      if (request.name !== 'FileNameTemplateFieldPreviewQuery') {
        return undefined;
      }

      return variables.template === '{{'
        ? invalid(request, variables)
        : // 打ち始めた後の問い合わせには応えず、前の結果が残る間を作る。
          undefined;
    });
    await renderWithRouter(<Field fallback="{{" />, environment);
    await wait();
    const input = screen.getByRole('textbox', { name: 'ファイル名のテンプレート' });
    expect(input.getAttribute('aria-invalid')).not.toBe('true');
    expect(screen.getByText('テンプレートが正しくありません: 1: unclosed action')).toBeTruthy();

    fireEvent.change(input, { target: { value: 'a' } });
    expect(input.getAttribute('aria-invalid')).not.toBe('true');
    await wait();
    expect(input.getAttribute('aria-invalid')).not.toBe('true');
  });
});

describe('変えられない利用者 (#2552)', () => {
  test('プレビューを問い合わせない', async () => {
    const requested: string[] = [];
    const environment = createTestEnvironment((request) => {
      requested.push(request.name);

      return undefined;
    });
    await renderWithRouter(<Field fallback="{{.Name}}" disabled />, environment);
    await wait();

    expect(requested).not.toContain('FileNameTemplateFieldPreviewQuery');
  });
});
