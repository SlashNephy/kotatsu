/**
 * @generated SignedSource<<1df2715d875e9507a923afc656febd4b>>
 * @relayHash 7f530df792433676132845782143843d
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 65bdb4a2934b290692ab67524de8915251045132ac1ce619ee5fb3e8314a357f

import { ConcreteRequest } from 'relay-runtime';
export type RecordingIdPlayGenerateCaptionsMutation$variables = {
  id: string;
};
export type RecordingIdPlayGenerateCaptionsMutation$data = {
  readonly generateRecordingCaptions: boolean;
};
export type RecordingIdPlayGenerateCaptionsMutation = {
  response: RecordingIdPlayGenerateCaptionsMutation$data;
  variables: RecordingIdPlayGenerateCaptionsMutation$variables;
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
    "name": "generateRecordingCaptions",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "RecordingIdPlayGenerateCaptionsMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "RecordingIdPlayGenerateCaptionsMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "cacheID": "7f530df792433676132845782143843d",
    "id": "65bdb4a2934b290692ab67524de8915251045132ac1ce619ee5fb3e8314a357f",
    "metadata": {},
    "name": "RecordingIdPlayGenerateCaptionsMutation",
    "operationKind": "mutation",
    "text": "mutation RecordingIdPlayGenerateCaptionsMutation(\n  $id: ID!\n) {\n  generateRecordingCaptions(id: $id)\n}\n"
  }
};
})();

(node as any).hash = "6d226bbba1f4c10673b446597e854216";

export default node;
