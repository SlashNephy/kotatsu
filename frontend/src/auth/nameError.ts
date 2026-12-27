// maxNameLength は、ユーザー名と表示名の上限 (文字数)。サーバーの maxUsernameLength、maxDisplayNameLength と同じ。
export const maxNameLength = 64;

export type NameError = 'surroundingSpace' | 'tooLong' | 'control';

// nameError は、サーバー (validName) が拒否する名前なら、その理由を返す。空の名前は、ボタンを押せなくするだけで、理由を出さない。
export function nameError(name: string): NameError | null {
  if (name === '') {
    return null;
  }
  if (name.trim() !== name) {
    return 'surroundingSpace';
  }
  // サーバーと同じく、コードポイント (Go の rune) で数える。
  if (Array.from(name).length > maxNameLength) {
    return 'tooLong';
  }
  if (/\p{Cc}/u.test(name)) {
    return 'control';
  }

  return null;
}
