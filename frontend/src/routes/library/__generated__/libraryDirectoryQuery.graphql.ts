/**
 * @generated SignedSource<<70e1229cba9849e8fba77892a5491f54>>
 * @relayHash fdd277772ea68959a20213ea3c8e802a
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 0cde79db0210efcae7d7d1e134dc24f078a7d632cc15c7fa8d69bac4333eb8a1

import { ConcreteRequest } from 'relay-runtime';
export type libraryDirectoryQuery$variables = {
  library: string;
  path: string;
};
export type libraryDirectoryQuery$data = {
  readonly libraryDirectory: {
    readonly entries: ReadonlyArray<{
      readonly directory: boolean;
      readonly modifiedAt: string;
      readonly name: string;
      readonly path: string;
      readonly size: number;
    }>;
    readonly names: ReadonlyArray<string>;
    readonly path: string;
  };
};
export type libraryDirectoryQuery = {
  response: libraryDirectoryQuery$data;
  variables: libraryDirectoryQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "library"
  },
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "path"
  }
],
v1 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "path",
  "storageKey": null
},
v2 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "library",
        "variableName": "library"
      },
      {
        "kind": "Variable",
        "name": "path",
        "variableName": "path"
      }
    ],
    "concreteType": "LibraryDirectory",
    "kind": "LinkedField",
    "name": "libraryDirectory",
    "plural": false,
    "selections": [
      (v1/*:: as any*/),
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "names",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "concreteType": "LibraryEntry",
        "kind": "LinkedField",
        "name": "entries",
        "plural": true,
        "selections": [
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "name",
            "storageKey": null
          },
          (v1/*:: as any*/),
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "directory",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "size",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "modifiedAt",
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
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "libraryDirectoryQuery",
    "selections": (v2/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "libraryDirectoryQuery",
    "selections": (v2/*:: as any*/)
  },
  "params": {
    "id": "0cde79db0210efcae7d7d1e134dc24f078a7d632cc15c7fa8d69bac4333eb8a1",
    "metadata": {},
    "name": "libraryDirectoryQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "36a3ecc7526cb3634f1b1d24f20a0747";

export default node;
