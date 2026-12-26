import { Code } from '@mantine/core';
import type { Meta, StoryObj } from '@storybook/react-vite';
import { userEvent } from 'storybook/test';

import { replaceProperty } from '../storybook/conditions';
import { CopyField } from './CopyField';

const url = 'http://tv.example/feeds/calendar/demo.ics';

const meta = {
  title: 'futon/CopyField',
  component: CopyField,
  args: {
    value: url,
    copyLabel: 'コピー',
    copiedLabel: 'コピーしました',
    icon: true,
    children: <Code>{url}</Code>,
  },
} satisfies Meta<typeof CopyField>;

export default meta;

type Story = StoryObj<typeof meta>;

export const Default: Story = {};

// ブラウザに拒否され、コピーできなかったとき。
export const Failed: Story = {
  beforeEach: () =>
    replaceProperty(navigator, 'clipboard', {
      writeText: () => Promise.reject(new Error('denied')),
    }),
  play: async ({ canvas }) => {
    await userEvent.click(await canvas.findByRole('button', { name: 'コピー' }));
    await canvas.findByRole('alert');
  },
};

// 値を画面に出していない所で、コピーできなかったとき。
export const FailedWithValue: Story = {
  ...Failed,
  args: { icon: false, children: undefined, showValueOnFailure: true },
};
