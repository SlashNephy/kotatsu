/**
 * @generated SignedSource<<dba2431cce16aa95e9c2e3073f1fa962>>
 * @relayHash 6190fc49c81fbe97c5c0b2c592866897
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 2f283c6a3a26c7636ee4f43d895eb995f13bf052493b9a11fadb405f59c8dc65

import { ConcreteRequest } from 'relay-runtime';
export type DeletionOrder = "OLDEST_FIRST" | "WATCHED_FIRST" | "%future added value";
export type StoragePoolInput = {
  deletionOrder?: DeletionOrder | null | undefined;
  minFreeBytes?: number | null | undefined;
  priority?: number | null | undefined;
};
export type storagePoolMutation$variables = {
  id: string;
  input: StoragePoolInput;
};
export type storagePoolMutation$data = {
  readonly updateStoragePool: {
    readonly deletionOrder: DeletionOrder;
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
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "deletionOrder",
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
    "id": "2f283c6a3a26c7636ee4f43d895eb995f13bf052493b9a11fadb405f59c8dc65",
    "metadata": {},
    "name": "storagePoolMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "5e9a35772d2a9dd6986e2baa388e33ca";

export default node;
