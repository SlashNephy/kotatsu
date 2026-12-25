/// <reference types="vite/client" />
import '@mantine/core/styles.css';
import '@mantine/notifications/styles.css';
import '../src/futon/global.css';
import '../src/i18n';

import { MantineProvider } from '@mantine/core';
import type { Preview } from '@storybook/react-vite';
import { configure } from 'storybook/test';

import { cssVariablesResolver, theme } from '../src/futon';

// Story の play で、要素が出るのを待つ上限 (findBy など)。既定の 1 秒では、CI のように並べて開くと、描画が間に合わないことがある。
configure({ asyncUtilTimeout: 10_000 });

const preview: Preview = {
  // ツールバーで、ライトとダークのテーマを切り替えて見られるようにする。
  globalTypes: {
    colorScheme: {
      description: 'テーマ',
      toolbar: {
        title: 'テーマ',
        icon: 'mirror',
        items: [
          { value: 'light', title: 'ライト' },
          { value: 'dark', title: 'ダーク' },
        ],
        dynamicTitle: true,
      },
    },
  },
  initialGlobals: { colorScheme: 'light' },
  decorators: [
    (Story, context) => (
      <MantineProvider
        theme={theme}
        cssVariablesResolver={cssVariablesResolver}
        forceColorScheme={context.globals['colorScheme'] === 'dark' ? 'dark' : 'light'}
      >
        <Story />
      </MantineProvider>
    ),
  ],
};

export default preview;
