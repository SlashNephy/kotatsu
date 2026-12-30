/**
 * @generated SignedSource<<0b317e97a437e1b4b73023817e31cd87>>
 * @relayHash 39a739b54a32088a6c98f2f781e5acc9
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 0b55e6accc50840ee64580eaf0444c2ae70b62a92a58a6af780c3591ebd51983

import { ConcreteRequest } from 'relay-runtime';
export type TunerServerDowntimesQuery$variables = Record<PropertyKey, never>;
export type TunerServerDowntimesQuery$data = {
  readonly tunerServerDowntimes: ReadonlyArray<{
    readonly endAt: string;
    readonly id: string;
    readonly startAt: string;
  }>;
};
export type TunerServerDowntimesQuery = {
  response: TunerServerDowntimesQuery$data;
  variables: TunerServerDowntimesQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": null,
    "concreteType": "TunerServerDowntime",
    "kind": "LinkedField",
    "name": "tunerServerDowntimes",
    "plural": true,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "id",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "startAt",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "endAt",
        "storageKey": null
      }
    ],
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": [],
    "kind": "Fragment",
    "metadata": null,
    "name": "TunerServerDowntimesQuery",
    "selections": (v0/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "TunerServerDowntimesQuery",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "id": "0b55e6accc50840ee64580eaf0444c2ae70b62a92a58a6af780c3591ebd51983",
    "metadata": {},
    "name": "TunerServerDowntimesQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "0e168fc3d4a9a682cb4a22e3b516e179";

export default node;
