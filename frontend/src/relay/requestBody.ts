import { getRequest, type GraphQLTaggedNode, type Variables } from 'relay-runtime';

// requestBody は、Relay の Environment を通さずに送る query と mutation の、要求の本文を返す。
// ページを閉じるときの keepalive の要求と、画面を出す前の要求で使う。
// 操作は graphql タグで書き、送る操作をすべて対応表 (queries.json) に載せる (設計書 9.1、#2862)。
export function requestBody(operation: GraphQLTaggedNode, variables: Variables = {}): string {
  return JSON.stringify({ query: getRequest(operation).params.text, variables });
}
