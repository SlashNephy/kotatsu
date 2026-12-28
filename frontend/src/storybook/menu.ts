import { userEvent, within } from 'storybook/test';

type Canvas = Pick<ReturnType<typeof within>, 'findAllByRole'>;

// chooseInMenu は、target の「⋮」のメニュー (MoreMenu) のうち最初のものから、item の操作を選ぶ。
export async function chooseInMenu(canvas: Canvas, target: RegExp | string, item: string) {
  const [trigger] = await canvas.findAllByRole('button', { name: target });
  await userEvent.click(trigger!);
  // メニューは、Story の外 (ポータル) に出る。
  await userEvent.click(await within(document.body).findByRole('menuitem', { name: item }));
}

// confirmDialog は、確認のダイアログ (ConfirmModal) の name のボタンを押す。
export async function confirmDialog(name: string) {
  const dialog = await within(document.body).findByRole('dialog');
  await userEvent.click(within(dialog).getByRole('button', { name }));
}
