/**
 * @generated SignedSource<<6864bac75e82ec53268e88e9e7e095f2>>
 * @relayHash bf8331dc70e5c79104e91b6ea9ed8d4d
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID dff46cf54825a3595a87849624ef15e651beb9c9ac7f0a8e06e03bffd258ccc4

import { ConcreteRequest } from 'relay-runtime';
export type ViewerSwitchGuardQuery$variables = Record<PropertyKey, never>;
export type ViewerSwitchGuardQuery$data = {
  readonly viewer: {
    readonly id: string;
  };
};
export type ViewerSwitchGuardQuery = {
  response: ViewerSwitchGuardQuery$data;
  variables: ViewerSwitchGuardQuery$variables;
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
    "name": "ViewerSwitchGuardQuery",
    "selections": (v0/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "ViewerSwitchGuardQuery",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "id": "dff46cf54825a3595a87849624ef15e651beb9c9ac7f0a8e06e03bffd258ccc4",
    "metadata": {},
    "name": "ViewerSwitchGuardQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "16b93808c1eda72a154e9ca3a8a03036";

export default node;
