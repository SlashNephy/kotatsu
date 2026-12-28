/**
 * @generated SignedSource<<edc53b872332a29a9de3e3be9b475486>>
 * @relayHash 8d4ea8524ef8f2a503b2163ff1648be2
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID d08919476eb9f22eca670d0f45cf6dd62b36d749a453addd7570244d3ac7a359

import { ConcreteRequest } from 'relay-runtime';
export type CaptionModelKind = "VAD" | "WHISPER" | "%future added value";
export type CaptionModelState = "DOWNLOADING" | "FAILED" | "NOT_PLACED" | "PLACED" | "%future added value";
export type CaptionModelsDownloadMutation$variables = {
  id: string;
};
export type CaptionModelsDownloadMutation$data = {
  readonly downloadCaptionModel: {
    readonly kind: CaptionModelKind;
    readonly state: CaptionModelState;
  };
};
export type CaptionModelsDownloadMutation = {
  response: CaptionModelsDownloadMutation$data;
  variables: CaptionModelsDownloadMutation$variables;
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
    "concreteType": "CaptionModelSlot",
    "kind": "LinkedField",
    "name": "downloadCaptionModel",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "kind",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "state",
        "storageKey": null
      }
    ],
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "CaptionModelsDownloadMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "CaptionModelsDownloadMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "d08919476eb9f22eca670d0f45cf6dd62b36d749a453addd7570244d3ac7a359",
    "metadata": {},
    "name": "CaptionModelsDownloadMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "3ecdc641663f740286638cfbcb34b3bf";

export default node;
