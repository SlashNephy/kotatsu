import { getRequest, type GraphQLTaggedNode, type Variables } from 'relay-runtime';

// requestBody は、Relay の Environment を通さずに送る query と mutation の、要求の本文を返す。
// ページを閉じるときの keepalive の要求と、画面を出す前の要求で使う。
// サーバーは、対応表 (queries.json) に載せた操作の ID だけを受け付けるので、操作は graphql タグで書く (設計書 9.1、#2864)。
export function requestBody(operation: GraphQLTaggedNode, variables: Variables = {}): string {
  return JSON.stringify({ documentId: getRequest(operation).params.id, variables });
}
