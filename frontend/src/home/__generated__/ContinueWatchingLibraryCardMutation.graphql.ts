/**
 * @generated SignedSource<<db0ae15c4bbef7552ca8497d301ea6b1>>
 * @relayHash b4b29604f1fe38aa95102c58cb089434
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 0fea4786ad4960f2c0d3ac6002f4936d959bc91a989e621aff7ff3034f035ca1

import { ConcreteRequest } from 'relay-runtime';
export type ContinueWatchingLibraryCardMutation$variables = {
  fileId: string;
};
export type ContinueWatchingLibraryCardMutation$data = {
  readonly clearLibraryWatchPosition: boolean;
};
export type ContinueWatchingLibraryCardMutation = {
  response: ContinueWatchingLibraryCardMutation$data;
  variables: ContinueWatchingLibraryCardMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "fileId"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "fileId",
        "variableName": "fileId"
      }
    ],
    "kind": "ScalarField",
    "name": "clearLibraryWatchPosition",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "ContinueWatchingLibraryCardMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "ContinueWatchingLibraryCardMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "cacheID": "b4b29604f1fe38aa95102c58cb089434",
    "id": "0fea4786ad4960f2c0d3ac6002f4936d959bc91a989e621aff7ff3034f035ca1",
    "metadata": {},
    "name": "ContinueWatchingLibraryCardMutation",
    "operationKind": "mutation",
    "text": "mutation ContinueWatchingLibraryCardMutation(\n  $fileId: String!\n) {\n  clearLibraryWatchPosition(fileId: $fileId)\n}\n"
  }
};
})();

(node as any).hash = "9eff5fe29009e17107bd85f519bffa99";

export default node;
