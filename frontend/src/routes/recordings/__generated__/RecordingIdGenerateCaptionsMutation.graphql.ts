/**
 * @generated SignedSource<<6c6a68d632d654a87dc046c752b60c89>>
 * @relayHash cbdea850d81976327f85ece25fc2b555
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID cca5165dd2c6231f51b5a374ee40e2d039737fd01ba3db81d496a2188757aac3

import { ConcreteRequest } from 'relay-runtime';
export type RecordingIdGenerateCaptionsMutation$variables = {
  id: string;
};
export type RecordingIdGenerateCaptionsMutation$data = {
  readonly generateRecordingCaptions: boolean;
};
export type RecordingIdGenerateCaptionsMutation = {
  response: RecordingIdGenerateCaptionsMutation$data;
  variables: RecordingIdGenerateCaptionsMutation$variables;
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
    "name": "RecordingIdGenerateCaptionsMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "RecordingIdGenerateCaptionsMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "cacheID": "cbdea850d81976327f85ece25fc2b555",
    "id": "cca5165dd2c6231f51b5a374ee40e2d039737fd01ba3db81d496a2188757aac3",
    "metadata": {},
    "name": "RecordingIdGenerateCaptionsMutation",
    "operationKind": "mutation",
    "text": "mutation RecordingIdGenerateCaptionsMutation(\n  $id: ID!\n) {\n  generateRecordingCaptions(id: $id)\n}\n"
  }
};
})();

(node as any).hash = "01c871af563a60915da121c9c86a3106";

export default node;
