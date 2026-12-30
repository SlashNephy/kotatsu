/**
 * @generated SignedSource<<77400d21e7142a4c7f8e1bb48eea44ed>>
 * @relayHash bcae3ad0056d35c86269f2e7d326f306
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 848925f27491a1e6a86cfe7354ae3b7311ddd27f14b7f8aaaf71807df72b020b

import { ConcreteRequest } from 'relay-runtime';
export type TunerServerDowntimesRemoveMutation$variables = {
  id: string;
};
export type TunerServerDowntimesRemoveMutation$data = {
  readonly removeTunerServerDowntime: string;
};
export type TunerServerDowntimesRemoveMutation = {
  response: TunerServerDowntimesRemoveMutation$data;
  variables: TunerServerDowntimesRemoveMutation$variables;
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
    "name": "removeTunerServerDowntime",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "TunerServerDowntimesRemoveMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "TunerServerDowntimesRemoveMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "848925f27491a1e6a86cfe7354ae3b7311ddd27f14b7f8aaaf71807df72b020b",
    "metadata": {},
    "name": "TunerServerDowntimesRemoveMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "6060c0e92cbd077f74a53b9d0e848c21";

export default node;
