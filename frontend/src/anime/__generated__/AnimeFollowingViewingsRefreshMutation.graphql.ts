/**
 * @generated SignedSource<<4e5916b6af3eafd6e105d630025982c7>>
 * @relayHash cc060fc71383afa3e746e7ae0be5468a
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 57d65bff73c80594b5bc7d85a1c616129f628040a514b1760f47fd02d110fc3d

import { ConcreteRequest } from 'relay-runtime';
export type AnimeFollowingViewingsRefreshMutation$variables = {
  tid: number;
};
export type AnimeFollowingViewingsRefreshMutation$data = {
  readonly refreshAnimeFollowingViewings: boolean;
};
export type AnimeFollowingViewingsRefreshMutation = {
  response: AnimeFollowingViewingsRefreshMutation$data;
  variables: AnimeFollowingViewingsRefreshMutation$variables;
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
    "kind": "ScalarField",
    "name": "refreshAnimeFollowingViewings",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "AnimeFollowingViewingsRefreshMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "AnimeFollowingViewingsRefreshMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "57d65bff73c80594b5bc7d85a1c616129f628040a514b1760f47fd02d110fc3d",
    "metadata": {},
    "name": "AnimeFollowingViewingsRefreshMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "221a8b856babc0e01eb5ad4932c6e082";

export default node;
