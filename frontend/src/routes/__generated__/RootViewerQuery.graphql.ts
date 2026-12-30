/**
 * @generated SignedSource<<a98d8bae038d43a1d63152018e9cd7a6>>
 * @relayHash d26fb0e6204d60a93b7f9ecfc99a4a5d
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 1633550b60e3459f4bdb858e43fbd7d099e576be68f310b228472aeaf9c60891

import { ConcreteRequest } from 'relay-runtime';
export type Role = "ADMIN" | "MEMBER" | "VIEWER" | "%future added value";
export type RootViewerQuery$variables = Record<PropertyKey, never>;
export type RootViewerQuery$data = {
  readonly viewer: {
    readonly id: string;
    readonly role: Role;
    readonly username: string;
  };
};
export type RootViewerQuery = {
  response: RootViewerQuery$data;
  variables: RootViewerQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": null,
    "concreteType": "User",
    "kind": "LinkedField",
    "name": "viewer",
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
        "name": "username",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "role",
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
    "name": "RootViewerQuery",
    "selections": (v0/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "RootViewerQuery",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "id": "1633550b60e3459f4bdb858e43fbd7d099e576be68f310b228472aeaf9c60891",
    "metadata": {},
    "name": "RootViewerQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "9d4ea3379cefca17ed8c3257af77984a";

export default node;
