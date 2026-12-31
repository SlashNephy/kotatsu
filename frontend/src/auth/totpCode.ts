// isCompleteTotpCode は、認証アプリのコードとして 6 桁の数字がそろっているかを返す。
// PinInput は途中の桁を消すと、その桁を空白で埋めた 6 文字を返すので、文字数では判定できない (#3114)。
export function isCompleteTotpCode(code: string): boolean {
  return /^\d{6}$/.test(code);
}
