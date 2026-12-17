import queries from '../../../backend/internal/web/graph/persisted/queries.json';

// documentText は、Relay の操作の本文を、ID と本文の対応表 (設計書 9.1) から返す。
// 生成物は ID だけを持つので、本文を実行するデモ、Storybook、テストで使う。通常のビルドには対応表を含めないので、画面のコードからは使わない。
// 本文を持つ操作 (テストが手で作ったもの) では、その本文を返す。
export function documentText(operation: {
  id: string | null | undefined;
  text?: string | null;
}): string {
  const text = operation.text ?? (queries as Record<string, string>)[operation.id ?? ''];
  if (text === undefined) {
    throw new Error(`no persisted query for ${operation.id}; run mise run //frontend:relay`);
  }

  return text;
}
