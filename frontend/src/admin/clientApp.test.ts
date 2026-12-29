import { describe, expect, test } from 'vitest';

import { canSaveClientApp } from './clientApp';

const registered = { clientId: 'client', configured: true };
const unregistered = { clientId: null, configured: false };

describe('canSaveClientApp', () => {
  test.each([
    ['未登録で、どちらも空', unregistered, '', '', false],
    ['未登録で、シークレットがない', unregistered, 'client', '', false],
    ['未登録で、シークレットが空白だけ', unregistered, 'client', '  ', false],
    ['未登録で、クライアント ID がない', unregistered, ' ', 'secret', false],
    ['未登録で、両方ある', unregistered, 'client', 'secret', true],
    ['登録済みで、何も変えていない', registered, ' client ', '', false],
    ['登録済みで、クライアント ID だけを変えた', registered, 'renamed', '', true],
    ['登録済みで、シークレットだけを入れた', registered, 'client', 'secret', true],
    ['登録済みで、シークレットが空白だけ', registered, 'renamed', '  ', false],
    ['登録済みで、クライアント ID を空にした (登録を消す)', registered, '', '', true],
    ['登録済みで、クライアント ID を空にしてシークレットを入れた', registered, '', 'secret', false],
  ] as const)('%s', (_, app, clientId, clientSecret, expected) => {
    expect(canSaveClientApp(app, clientId, clientSecret)).toBe(expected);
  });
});
