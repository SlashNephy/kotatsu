import { cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createDemoEnvironment, renderWithRouter } from '../test/route';
import { ReservationSettingsDialog } from './ReservationSettingsDialog';

afterEach(cleanup);

describe('ReservationSettingsDialog', () => {
  test('ファイル名のテンプレートが誤っていれば保存させず、直せば保存できる', async () => {
    let id = '';
    const environment = createDemoEnvironment((root) => {
      const search = root['searchPrograms'] as (args: { conditions: object; first: number }) => {
        edges: { node: { id: string } }[];
      };
      id = search({ conditions: {}, first: 1 }).edges[0]!.node.id;

      return {
        previewFileName: ({ template }: { template: string }) =>
          template === '{{'
            ? { fileName: null, error: '1: unclosed action' }
            : { fileName: 'x.m2ts', error: null },
      };
    });
    await renderWithRouter(<ReservationSettingsDialog id={id} onClose={vi.fn()} />, environment);
    const template = await screen.findByRole('textbox', {
      name: 'この予約のファイル名のテンプレート',
    });
    const save = () => screen.getByRole<HTMLButtonElement>('button', { name: '予約' });
    expect(save().disabled).toBe(false);

    fireEvent.change(template, { target: { value: '{{' } });
    await waitFor(() => expect(save().disabled).toBe(true));

    fireEvent.change(template, { target: { value: '{{.Name}}' } });
    expect(save().disabled).toBe(false);
  });
});
