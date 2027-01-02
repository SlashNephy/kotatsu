/**
 * @generated SignedSource<<aa03251efd01cd3d50a4cdd4b97a6612>>
 * @relayHash 26b20605b53957c89faa65a19171c41c
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 01cd4d74b8656acad7a1fba736eb9d34cfa4f79559f973d8856ec0c8e7fb26f1

import { ConcreteRequest } from 'relay-runtime';
export type liveTimeshiftServicesQuery$variables = Record<PropertyKey, never>;
export type liveTimeshiftServicesQuery$data = {
  readonly timeshiftServices: ReadonlyArray<{
    readonly id: string;
  }>;
};
export type liveTimeshiftServicesQuery = {
  response: liveTimeshiftServicesQuery$data;
  variables: liveTimeshiftServicesQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": null,
    "concreteType": "Service",
    "kind": "LinkedField",
    "name": "timeshiftServices",
    "plural": true,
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
    "argumentDefinitions": [],
    "kind": "Fragment",
    "metadata": null,
    "name": "liveTimeshiftServicesQuery",
    "selections": (v0/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "liveTimeshiftServicesQuery",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "id": "01cd4d74b8656acad7a1fba736eb9d34cfa4f79559f973d8856ec0c8e7fb26f1",
    "metadata": {},
    "name": "liveTimeshiftServicesQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "3fb97e04febcb6540155fe671a046604";

export default node;
