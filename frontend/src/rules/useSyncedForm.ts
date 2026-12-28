import { useState } from 'react';

// useSyncedForm は、サーバーの値 initial から作るフォームの入力を持つ (#533)。
// 編集の画面は、ストアにある値ですぐに描き、裏でサーバーから読み直すので、initial は後から変わる。
// 入力を触っていない間は、新しい initial を入れ直す。触った後に入力と違う initial が届いたら、入力を残して outdated を立てる。
// 入力と同じ initial が届いたら (保存した結果など)、触っていない状態に戻す。same は、2 つの値が同じ内容かどうかを返す。
// 保存を送るときに markSent を呼ぶと、応答を待つ間に入力を続けても、送った値が届いたことをほかでの変更とみなさない。
// 送った値の記録は、その値が届くか、保存に失敗して forgetSent を呼ぶまで残す。残し続けると、後でほかの人が同じ値に戻したときに伝えられない。
export function useSyncedForm<T>(initial: T, same: (a: T, b: T) => boolean) {
  const [form, setForm] = useState(initial);
  const [base, setBase] = useState(initial);
  const [touched, setTouched] = useState(false);
  const [outdated, setOutdated] = useState(false);
  const [sent, setSent] = useState<T | null>(null);

  // 描画の中で、前に受け取った initial と比較して入れ直す。effect で入れ直すと、古い入力で一度描いてしまう。
  if (!same(initial, base)) {
    setBase(initial);
    if (!touched || same(initial, form)) {
      setForm(initial);
      setTouched(false);
      setOutdated(false);
      setSent(null);
    } else if (sent !== null && same(initial, sent)) {
      setOutdated(false);
      setSent(null);
    } else {
      setOutdated(true);
    }
  }

  return {
    form,
    // outdated は、入力を触った後に、サーバーの値が変わったかどうか。
    outdated,
    // dirty は、入力を触り、サーバーの値と違う内容にしたかどうか。保存していない入力があるかを見るのに使う (#2531)。
    dirty: touched && !same(form, base),
    set: (patch: Partial<T>) => {
      setTouched(true);
      setForm((prev) => ({ ...prev, ...patch }));
    },
    // markSent は、今の入力を、保存のために送った値として記録する。
    markSent: () => setSent(form),
    // forgetSent は、保存に失敗したときに、markSent の記録を消す。
    forgetSent: () => setSent(null),
    // reload は、入力を破棄して、サーバーの値を入れ直す。
    reload: () => {
      setForm(initial);
      setTouched(false);
      setOutdated(false);
      setSent(null);
    },
  };
}
