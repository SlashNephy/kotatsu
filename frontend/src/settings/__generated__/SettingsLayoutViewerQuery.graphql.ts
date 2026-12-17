/**
 * @generated SignedSource<<bea21324b820c50ebc5b8a1039de18d9>>
 * @relayHash 8d0de3b8b0d0acf815919539cba3169a
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID f6acfb9c6e92eea2933a0c46bb12c4a2872098e50a4ca3e2c2c2c46afbfb9f34

import { ConcreteRequest } from 'relay-runtime';
export type Role = "ADMIN" | "MEMBER" | "VIEWER" | "%future added value";
export type SettingsLayoutViewerQuery$variables = Record<PropertyKey, never>;
export type SettingsLayoutViewerQuery$data = {
  readonly viewer: {
    readonly role: Role;
  };
};
export type SettingsLayoutViewerQuery = {
  response: SettingsLayoutViewerQuery$data;
  variables: SettingsLayoutViewerQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "role",
  "storageKey": null
};
return {
  "fragment": {
    "argumentDefinitions": [],
    "kind": "Fragment",
    "metadata": null,
    "name": "SettingsLayoutViewerQuery",
    "selections": [
      {
        "alias": null,
        "args": null,
        "concreteType": "User",
        "kind": "LinkedField",
        "name": "viewer",
        "plural": false,
        "selections": [
          (v0/*:: as any*/)
        ],
        "storageKey": null
      }
    ],
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "SettingsLayoutViewerQuery",
    "selections": [
      {
        "alias": null,
        "args": null,
        "concreteType": "User",
        "kind": "LinkedField",
        "name": "viewer",
        "plural": false,
        "selections": [
          (v0/*:: as any*/),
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
    ]
  },
  "params": {
    "cacheID": "8d0de3b8b0d0acf815919539cba3169a",
    "id": "f6acfb9c6e92eea2933a0c46bb12c4a2872098e50a4ca3e2c2c2c46afbfb9f34",
    "metadata": {},
    "name": "SettingsLayoutViewerQuery",
    "operationKind": "query",
    "text": "query SettingsLayoutViewerQuery {\n  viewer {\n    role\n    id\n  }\n}\n"
  }
};
})();

(node as any).hash = "91ffc3a1c97d064f9c0e14935eb41df9";

export default node;
