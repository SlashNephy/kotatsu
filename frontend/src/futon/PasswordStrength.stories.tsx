import type { Meta, StoryObj } from '@storybook/react-vite';

import { checkStrength } from '../password/zxcvbn';
import { PasswordStrength } from './PasswordStrength';

const meta = {
  title: 'futon/PasswordStrength',
  component: PasswordStrength,
  args: { strength: null },
} satisfies Meta<typeof PasswordStrength>;

export default meta;

type Story = StoryObj<typeof meta>;

export const Weak: Story = { args: { strength: checkStrength('kotatsu123', ['kotatsu']) } };

export const Strong: Story = {
  args: { strength: checkStrength('みかんと猫とこたつの冬休み', ['kotatsu']) },
};
