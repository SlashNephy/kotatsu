import type { Page } from '@playwright/test';

// StorybookChannel は、Storybook が出来事を通知するチャンネルのうち、ここで使う部分。last は、event を最後に通知したときの引数を返す。
type StorybookChannel = { last: (event: string) => unknown[] | undefined };

// timeout は、Story を描いて play を終えるまで待つ上限 (ms)。play.spec.ts のテストの上限より短くし、
// 終わらなかった Story も、テストの時間切れではなく、ここで返す説明で示す。
const timeout = 45_000;

// waitForStory は、開いた Story が play を終えるまで待ち、起きたエラーの説明を返す。エラーがなければ、空の配列を返す。
export async function waitForStory(page: Page): Promise<string[]> {
  const handle = await page
    .waitForFunction(
      () => {
        const channel = (
          globalThis as unknown as { __STORYBOOK_ADDONS_CHANNEL__?: StorybookChannel }
        ).__STORYBOOK_ADDONS_CHANNEL__;
        if (channel === undefined) {
          return null;
        }
        const messageOf = (value: unknown) => {
          const { message, description } = (value ?? {}) as {
            message?: string;
            description?: string;
          };
          const text = message ?? description ?? JSON.stringify(value);

          // Testing Library は、メッセージの後ろに DOM の全体を付けるので、除く。
          return text.split('\n\nIgnored nodes:')[0]!.trim();
        };
        const errors = [
          'playFunctionThrewException',
          'unhandledErrorsWhilePlaying',
          'storyThrewException',
          'storyErrored',
          'storyMissing',
        ].flatMap((event) => {
          const args = channel.last(event);

          return args === undefined
            ? []
            : [`${event}: ${[args[0] ?? 'no details'].flat().map(messageOf).join(', ')}`];
        });
        const finished = channel.last('storyFinished')?.[0] as { status: string } | undefined;
        // 見つからない Story では、storyFinished が届かない。
        if (finished === undefined && errors.length === 0) {
          return null;
        }
        if (finished?.status === 'error' && errors.length === 0) {
          errors.push('storyFinished: error');
        }

        return { errors };
      },
      undefined,
      { polling: 100, timeout },
    )
    .catch((error: unknown) => {
      if (error instanceof Error && error.name === 'TimeoutError') {
        return null;
      }
      throw error;
    });

  const result = await handle?.jsonValue();

  return result?.errors ?? [`the story did not finish within ${timeout} ms`];
}
