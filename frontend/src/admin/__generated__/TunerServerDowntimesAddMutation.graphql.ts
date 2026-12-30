/**
 * @generated SignedSource<<e00e3644a85d36806b7443824d80e090>>
 * @relayHash 0bb2a6b7659ea24880610ed55159cb51
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID b3c9c3c838f19bbf2d9617d0acd35f92bfabb0d1eb8af56e7b471aee7fcf85ad

import { ConcreteRequest } from 'relay-runtime';
export type TunerServerDowntimesAddMutation$variables = {
  endAt: string;
  startAt: string;
};
export type TunerServerDowntimesAddMutation$data = {
  readonly addTunerServerDowntime: {
    readonly id: string;
  };
};
export type TunerServerDowntimesAddMutation = {
  response: TunerServerDowntimesAddMutation$data;
  variables: TunerServerDowntimesAddMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "endAt"
},
v1 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "startAt"
},
v2 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "endAt",
        "variableName": "endAt"
      },
      {
        "kind": "Variable",
        "name": "startAt",
        "variableName": "startAt"
      }
    ],
    "concreteType": "TunerServerDowntime",
    "kind": "LinkedField",
    "name": "addTunerServerDowntime",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "id",
        "storageKey": null
      }
    ],
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": [
      (v0/*:: as any*/),
      (v1/*:: as any*/)
    ],
    "kind": "Fragment",
    "metadata": null,
    "name": "TunerServerDowntimesAddMutation",
    "selections": (v2/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [
      (v1/*:: as any*/),
      (v0/*:: as any*/)
    ],
    "kind": "Operation",
    "name": "TunerServerDowntimesAddMutation",
    "selections": (v2/*:: as any*/)
  },
  "params": {
    "id": "b3c9c3c838f19bbf2d9617d0acd35f92bfabb0d1eb8af56e7b471aee7fcf85ad",
    "metadata": {},
    "name": "TunerServerDowntimesAddMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "6fb444e0a133215e5a07c0510cc81292";

export default node;
