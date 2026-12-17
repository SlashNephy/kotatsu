/**
 * @generated SignedSource<<2ea12709fd16e6f5d1954103af7e315d>>
 * @relayHash 01d11c6fcc2ae12d40aab7591099ff24
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID aeb89292ed223b35d7e416ccf78634280960949ec873d66e95cc2f4977199211

import { ConcreteRequest } from 'relay-runtime';
export type RecordingIdDetectCmMutation$variables = {
  id: string;
};
export type RecordingIdDetectCmMutation$data = {
  readonly detectRecordingCm: boolean;
};
export type RecordingIdDetectCmMutation = {
  response: RecordingIdDetectCmMutation$data;
  variables: RecordingIdDetectCmMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "id"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "id",
        "variableName": "id"
      }
    ],
    "kind": "ScalarField",
    "name": "detectRecordingCm",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "RecordingIdDetectCmMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "RecordingIdDetectCmMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "aeb89292ed223b35d7e416ccf78634280960949ec873d66e95cc2f4977199211",
    "metadata": {},
    "name": "RecordingIdDetectCmMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "720449932722eed535ca4585949329dc";

export default node;
