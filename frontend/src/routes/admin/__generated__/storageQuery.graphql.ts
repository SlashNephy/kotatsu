/**
 * @generated SignedSource<<8827f1892f41a9c7411c2131eb9bf9a1>>
 * @relayHash 0722267b4d25d7460f85193f0543ba34
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID c0ce8aae27adda944c565cf73c1e3e7c78670f62e543c2cdd15743dfff46f748

import { ConcreteRequest } from 'relay-runtime';
export type DeletionOrder = "OLDEST_FIRST" | "WATCHED_FIRST" | "%future added value";
export type storageQuery$variables = Record<PropertyKey, never>;
export type storageQuery$data = {
  readonly systemSettings: {
    readonly captureMinFreeBytes: number;
  };
  readonly systemStatus: {
    readonly pools: ReadonlyArray<{
      readonly deletionOrder: DeletionOrder;
      readonly freeBytes: number | null | undefined;
      readonly id: string;
      readonly minFreeBytes: number;
      readonly path: string;
      readonly priority: number;
      readonly totalBytes: number | null | undefined;
    }>;
  };
};
export type storageQuery = {
  response: storageQuery$data;
  variables: storageQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": null,
    "concreteType": "SystemStatus",
    "kind": "LinkedField",
    "name": "systemStatus",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "concreteType": "StoragePool",
        "kind": "LinkedField",
        "name": "pools",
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
            "name": "path",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "priority",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "minFreeBytes",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "deletionOrder",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "freeBytes",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "totalBytes",
            "storageKey": null
          }
        ],
        "storageKey": null
      }
    ],
    "storageKey": null
  },
  {
    "alias": null,
    "args": null,
    "concreteType": "SystemSettings",
    "kind": "LinkedField",
    "name": "systemSettings",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "captureMinFreeBytes",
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
    "name": "storageQuery",
    "selections": (v0/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "storageQuery",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "id": "c0ce8aae27adda944c565cf73c1e3e7c78670f62e543c2cdd15743dfff46f748",
    "metadata": {},
    "name": "storageQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "d484125456c175ebade1c8a43726735f";

export default node;
