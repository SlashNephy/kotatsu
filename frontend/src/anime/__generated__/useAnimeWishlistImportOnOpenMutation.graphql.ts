/**
 * @generated SignedSource<<6b5278b03f6e36c210d7a578b4250448>>
 * @relayHash 11ce000ceefaeedc0a62875ba8d1d9a0
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID bd943f17470d264a23361ae93527a09040f3c2e42c78bfb894fccc1c1f49c268

import { ConcreteRequest } from 'relay-runtime';
export type useAnimeWishlistImportOnOpenMutation$variables = Record<PropertyKey, never>;
export type useAnimeWishlistImportOnOpenMutation$data = {
  readonly refreshAnimeWishlist: boolean;
};
export type useAnimeWishlistImportOnOpenMutation = {
  response: useAnimeWishlistImportOnOpenMutation$data;
  variables: useAnimeWishlistImportOnOpenMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Literal",
        "name": "force",
        "value": false
      }
    ],
    "kind": "ScalarField",
    "name": "refreshAnimeWishlist",
    "storageKey": "refreshAnimeWishlist(force:false)"
  }
];
return {
  "fragment": {
    "argumentDefinitions": [],
    "kind": "Fragment",
    "metadata": null,
    "name": "useAnimeWishlistImportOnOpenMutation",
    "selections": (v0/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "useAnimeWishlistImportOnOpenMutation",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "cacheID": "11ce000ceefaeedc0a62875ba8d1d9a0",
    "id": "bd943f17470d264a23361ae93527a09040f3c2e42c78bfb894fccc1c1f49c268",
    "metadata": {},
    "name": "useAnimeWishlistImportOnOpenMutation",
    "operationKind": "mutation",
    "text": "mutation useAnimeWishlistImportOnOpenMutation {\n  refreshAnimeWishlist(force: false)\n}\n"
  }
};
})();

(node as any).hash = "2adb0185582ccb1701317fd8865ee7b8";

export default node;
