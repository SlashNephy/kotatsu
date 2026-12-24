import { userEvent, within } from 'storybook/test';

type Canvas = Pick<ReturnType<typeof within>, 'findAllByRole'>;

// chooseInMenu は、target の「⋮」のメニュー (MoreMenu) のうち最初のものから、item の操作を選ぶ。
export async function chooseInMenu(canvas: Canvas, target: RegExp | string, item: string) {
  const [trigger] = await canvas.findAllByRole('button', { name: target });
  await userEvent.click(trigger!);
  // メニューは、Story の外 (ポータル) に出る。
  await userEvent.click(await within(document.body).findByRole('menuitem', { name: item }));
}
