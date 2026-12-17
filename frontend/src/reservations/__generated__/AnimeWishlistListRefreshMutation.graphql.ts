/**
 * @generated SignedSource<<0a75271e08a9c3313eafaf074005d5b5>>
 * @relayHash b04e36bcbc1d15a2308c7323b8a01073
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID f0a21417f1fb6fa62da4f741a951c12f1d2ce05ab82d629bbf1ce4de39a530ea

import { ConcreteRequest } from 'relay-runtime';
export type AnimeWishlistListRefreshMutation$variables = Record<PropertyKey, never>;
export type AnimeWishlistListRefreshMutation$data = {
  readonly refreshAnimeWishlist: boolean;
};
export type AnimeWishlistListRefreshMutation = {
  response: AnimeWishlistListRefreshMutation$data;
  variables: AnimeWishlistListRefreshMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": null,
    "kind": "ScalarField",
    "name": "refreshAnimeWishlist",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": [],
    "kind": "Fragment",
    "metadata": null,
    "name": "AnimeWishlistListRefreshMutation",
    "selections": (v0/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "AnimeWishlistListRefreshMutation",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "cacheID": "b04e36bcbc1d15a2308c7323b8a01073",
    "id": "f0a21417f1fb6fa62da4f741a951c12f1d2ce05ab82d629bbf1ce4de39a530ea",
    "metadata": {},
    "name": "AnimeWishlistListRefreshMutation",
    "operationKind": "mutation",
    "text": "mutation AnimeWishlistListRefreshMutation {\n  refreshAnimeWishlist\n}\n"
  }
};
})();

(node as any).hash = "910c60f526d5286d17b2ff07e900b739";

export default node;
