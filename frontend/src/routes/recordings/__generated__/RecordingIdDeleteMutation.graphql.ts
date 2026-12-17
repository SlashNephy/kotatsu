/**
 * @generated SignedSource<<d29326581e1693ca94d6a022dde9df1f>>
 * @relayHash 9615408ee434b127576a904314c627ef
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 5e3bdbeda011395a9fdd5c4bd5503580cb991e604f8ac355b8438932350a2a7c

import { ConcreteRequest } from 'relay-runtime';
export type RecordingIdDeleteMutation$variables = {
  id: string;
};
export type RecordingIdDeleteMutation$data = {
  readonly deleteRecording: string;
};
export type RecordingIdDeleteMutation = {
  response: RecordingIdDeleteMutation$data;
  variables: RecordingIdDeleteMutation$variables;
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
    "name": "deleteRecording",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "RecordingIdDeleteMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "RecordingIdDeleteMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "cacheID": "9615408ee434b127576a904314c627ef",
    "id": "5e3bdbeda011395a9fdd5c4bd5503580cb991e604f8ac355b8438932350a2a7c",
    "metadata": {},
    "name": "RecordingIdDeleteMutation",
    "operationKind": "mutation",
    "text": "mutation RecordingIdDeleteMutation(\n  $id: ID!\n) {\n  deleteRecording(id: $id)\n}\n"
  }
};
})();

(node as any).hash = "af9e0a797e321a932874c8b2b206a8c8";

export default node;
