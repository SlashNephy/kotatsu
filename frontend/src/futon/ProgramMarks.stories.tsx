import type { Meta, StoryObj } from '@storybook/react-vite';

import { Text } from '@mantine/core';

import { longProgramNames } from '../storybook/longText';
import { ProgramTitle } from './ProgramMarks';

const meta = {
  title: 'futon/ProgramTitle',
  component: ProgramTitle,
} satisfies Meta<typeof ProgramTitle>;

export default meta;

type Story = StoryObj<typeof meta>;

export const Plain: Story = { args: { name: 'ニュース' } };

export const WithMarks: Story = { args: { name: '科捜研の女１６　＃５🈖🈑🈞' } };

export const EnglishMarks: Story = { args: { name: '世界遺産🆞🆠🅊' } };

// 1 行で省略する行 (Text の truncate) に置いたとき。マークが幅に収まらなくても、行の高さは 1 行のままにする。
export const Truncated: Story = {
  args: { name: longProgramNames[2] },
  render: (args) => (
    <Text size="sm" w={120} truncate data-testid="truncated-title">
      <ProgramTitle {...args} />
    </Text>
  ),
};

export const Hoka: Story = { args: { name: 'クレヨンしんちゃん　【流れ板しんのすけ】🈀🈓🈖🈑' } };
