/**
 * @generated SignedSource<<ebc23851bfebee02220ee8a45af57502>>
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

import { ConcreteRequest } from 'relay-runtime';
export type WatchedToggleMutation$variables = {
  id: string;
  watched: boolean;
};
export type WatchedToggleMutation$data = {
  readonly setRecordingWatched: {
    readonly id: string;
    readonly watched: boolean;
  };
};
export type WatchedToggleMutation = {
  response: WatchedToggleMutation$data;
  variables: WatchedToggleMutation$variables;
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
    "name": "watched"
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
        "name": "watched",
        "variableName": "watched"
      }
    ],
    "concreteType": "Recording",
    "kind": "LinkedField",
    "name": "setRecordingWatched",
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
        "name": "watched",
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
    "name": "WatchedToggleMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "WatchedToggleMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "cacheID": "199f6acb94711ce944a557da321e87a8",
    "id": null,
    "metadata": {},
    "name": "WatchedToggleMutation",
    "operationKind": "mutation",
    "text": "mutation WatchedToggleMutation(\n  $id: ID!\n  $watched: Boolean!\n) {\n  setRecordingWatched(id: $id, watched: $watched) {\n    id\n    watched\n  }\n}\n"
  }
};
})();

(node as any).hash = "8eb30fb9bf8fbfc269d369469ec14ef8";

export default node;
