/**
 * @generated SignedSource<<6d8ff0b9f7d291b67bed5c01469cbf85>>
 * @relayHash f697f948f16d444569968f9bd0976cd5
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 6a945082b2217759a3b4762c062b527b1fdba244b15fd49bcd2990a87e478931

import { ConcreteRequest } from 'relay-runtime';
export type RecordingIdReanalyzeMutation$variables = {
  id: string;
};
export type RecordingIdReanalyzeMutation$data = {
  readonly reanalyzeRecording: boolean;
};
export type RecordingIdReanalyzeMutation = {
  response: RecordingIdReanalyzeMutation$data;
  variables: RecordingIdReanalyzeMutation$variables;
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
    "name": "reanalyzeRecording",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "RecordingIdReanalyzeMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "RecordingIdReanalyzeMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "cacheID": "f697f948f16d444569968f9bd0976cd5",
    "id": "6a945082b2217759a3b4762c062b527b1fdba244b15fd49bcd2990a87e478931",
    "metadata": {},
    "name": "RecordingIdReanalyzeMutation",
    "operationKind": "mutation",
    "text": "mutation RecordingIdReanalyzeMutation(\n  $id: ID!\n) {\n  reanalyzeRecording(id: $id)\n}\n"
  }
};
})();

(node as any).hash = "6c6278e55e572e12c4b371887c472c1f";

export default node;
