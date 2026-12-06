import { cleanup, screen } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createDemoEnvironment, renderRoute } from '../test/route';
import { Route as AnimeRoute } from './anime';
import { Route as DramaRoute } from './drama';

afterEach(() => {
  cleanup();
});

describe('アニメとドラマの画面の状態の絞り込み', () => {
  test.each([
    { name: 'アニメ', route: AnimeRoute, id: '/anime', watching: '見てる' },
    { name: 'ドラマ', route: DramaRoute, id: '/drama', watching: '見ている' },
  ])(
    '$name: 「すべて」を置かず、前に「すべて」を選んだ URL は「見てる」で絞る',
    async ({ route, id, watching }) => {
      await renderRoute(route, id, `${id}?status=all`, createDemoEnvironment());

      const options = (await screen.findAllByRole('radio')).filter((radio) =>
        ['WATCHING', 'WANNA_WATCH', 'all'].includes((radio as HTMLInputElement).value),
      ) as HTMLInputElement[];
      expect(options.map((radio) => radio.value)).toEqual(['WATCHING', 'WANNA_WATCH']);
      expect(screen.getByRole('radio', { name: watching })).toHaveProperty('checked', true);
    },
  );
});
