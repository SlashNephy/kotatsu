/**
 * @generated SignedSource<<b5c994253c0979fa0adc40206744f836>>
 * @relayHash 4e3dab090848352ecb2a7ece175899e4
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 0e3340e72ac2f8aad86465b67c06811f11980dc197dd795029592c8a2989bae7

import { ConcreteRequest } from 'relay-runtime';
export type AnimeLibraryCreateRuleMutation$variables = {
  tid: number;
};
export type AnimeLibraryCreateRuleMutation$data = {
  readonly createAnimeWishlistRule: {
    readonly id: string;
    readonly name: string;
  };
};
export type AnimeLibraryCreateRuleMutation = {
  response: AnimeLibraryCreateRuleMutation$data;
  variables: AnimeLibraryCreateRuleMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "tid"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "tid",
        "variableName": "tid"
      }
    ],
    "concreteType": "Rule",
    "kind": "LinkedField",
    "name": "createAnimeWishlistRule",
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
        "name": "name",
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
    "name": "AnimeLibraryCreateRuleMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "AnimeLibraryCreateRuleMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "cacheID": "4e3dab090848352ecb2a7ece175899e4",
    "id": "0e3340e72ac2f8aad86465b67c06811f11980dc197dd795029592c8a2989bae7",
    "metadata": {},
    "name": "AnimeLibraryCreateRuleMutation",
    "operationKind": "mutation",
    "text": "mutation AnimeLibraryCreateRuleMutation(\n  $tid: Int!\n) {\n  createAnimeWishlistRule(tid: $tid) {\n    id\n    name\n  }\n}\n"
  }
};
})();

(node as any).hash = "44a2332b85c6743eed4f68f7a067f00f";

export default node;
