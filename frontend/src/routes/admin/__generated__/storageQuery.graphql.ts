/**
 * @generated SignedSource<<72b89cb8556e54a23fd6f29a54f7bea7>>
 * @relayHash 4607613e83016361938b2ef252650724
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 35a98485cb15e7ea7c04b889a25b38b48fb5e1f5228e78ddd8686710b1e213ee

import { ConcreteRequest } from 'relay-runtime';
export type storageQuery$variables = Record<PropertyKey, never>;
export type storageQuery$data = {
  readonly systemSettings: {
    readonly captureMinFreeBytes: number;
  };
  readonly systemStatus: {
    readonly pools: ReadonlyArray<{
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
    "cacheID": "4607613e83016361938b2ef252650724",
    "id": "35a98485cb15e7ea7c04b889a25b38b48fb5e1f5228e78ddd8686710b1e213ee",
    "metadata": {},
    "name": "storageQuery",
    "operationKind": "query",
    "text": "query storageQuery {\n  systemStatus {\n    pools {\n      id\n      path\n      priority\n      minFreeBytes\n      freeBytes\n      totalBytes\n    }\n  }\n  systemSettings {\n    captureMinFreeBytes\n  }\n}\n"
  }
};
})();

(node as any).hash = "15d29a0ea94e2ebbb298a92d7d2fa4c3";

export default node;
