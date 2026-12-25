/**
 * @generated SignedSource<<0160412c0ea1e56c223c5e5bfc88231a>>
 * @relayHash 1611dccd5d09514f3cfd681a5e40249a
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 3a91e798dc9c56f810cba162f4a72d891005e50a0e2b6f04890efc79749a8047

import { ConcreteRequest } from 'relay-runtime';
export type PreferencesSyncQuery$variables = Record<PropertyKey, never>;
export type PreferencesSyncQuery$data = {
  readonly playerSettings: {
    readonly preferences: ReadonlyArray<{
      readonly key: string;
      readonly value: string;
    }>;
  };
  readonly viewer: {
    readonly id: string;
  };
};
export type PreferencesSyncQuery = {
  response: PreferencesSyncQuery$data;
  variables: PreferencesSyncQuery$variables;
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
  },
  {
    "alias": null,
    "args": null,
    "concreteType": "PlayerSettings",
    "kind": "LinkedField",
    "name": "playerSettings",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "concreteType": "Preference",
        "kind": "LinkedField",
        "name": "preferences",
        "plural": true,
        "selections": [
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "key",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "value",
            "storageKey": null
          }
        ],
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
    "name": "PreferencesSyncQuery",
    "selections": (v0/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "PreferencesSyncQuery",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "id": "3a91e798dc9c56f810cba162f4a72d891005e50a0e2b6f04890efc79749a8047",
    "metadata": {},
    "name": "PreferencesSyncQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "1b1c6feaaee1f07a2722654a973d0793";

export default node;
