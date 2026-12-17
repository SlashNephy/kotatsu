/**
 * @generated SignedSource<<a8bd6d4041aeff4681d9b07b3fc4b09a>>
 * @relayHash 925e3ff7806c0d121c9d93350422ccf5
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 0cd372ed5d2830859e3dbb7c5a1ff027c26492b1f77908904840570ab7a5c89d

import { ConcreteRequest } from 'relay-runtime';
export type StoragePoolInput = {
  minFreeBytes?: number | null | undefined;
  priority?: number | null | undefined;
};
export type storagePoolMutation$variables = {
  id: string;
  input: StoragePoolInput;
};
export type storagePoolMutation$data = {
  readonly updateStoragePool: {
    readonly id: string;
    readonly minFreeBytes: number;
    readonly priority: number;
  };
};
export type storagePoolMutation = {
  response: storagePoolMutation$data;
  variables: storagePoolMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "id"
  },
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "input"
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
      },
      {
        "kind": "Variable",
        "name": "input",
        "variableName": "input"
      }
    ],
    "concreteType": "StoragePool",
    "kind": "LinkedField",
    "name": "updateStoragePool",
    "plural": false,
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
        "name": "priority",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "minFreeBytes",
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
    "name": "storagePoolMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "storagePoolMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "cacheID": "925e3ff7806c0d121c9d93350422ccf5",
    "id": "0cd372ed5d2830859e3dbb7c5a1ff027c26492b1f77908904840570ab7a5c89d",
    "metadata": {},
    "name": "storagePoolMutation",
    "operationKind": "mutation",
    "text": "mutation storagePoolMutation(\n  $id: String!\n  $input: StoragePoolInput!\n) {\n  updateStoragePool(id: $id, input: $input) {\n    id\n    priority\n    minFreeBytes\n  }\n}\n"
  }
};
})();

(node as any).hash = "8f8089acc4a189b28dcf8b52d01a6863";

export default node;
