/**
 * @generated SignedSource<<33029a7e6469592e3aef68a2446c1704>>
 * @relayHash a5ee9475111457bcb2f539983f78490f
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 663da8253ed1098b9b39987cae67f63fccd6a299458e60748cded7e247c28cc0

import { ConcreteRequest } from 'relay-runtime';
export type OrphanFilesQuery$variables = Record<PropertyKey, never>;
export type OrphanFilesQuery$data = {
  readonly orphanFiles: ReadonlyArray<{
    readonly foreignFiles: ReadonlyArray<string>;
    readonly modifiedAt: string;
    readonly path: string;
    readonly poolId: string | null | undefined;
    readonly segmentDir: boolean;
    readonly size: number;
  }>;
};
export type OrphanFilesQuery = {
  response: OrphanFilesQuery$data;
  variables: OrphanFilesQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": null,
    "concreteType": "OrphanFile",
    "kind": "LinkedField",
    "name": "orphanFiles",
    "plural": true,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "poolId",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "path",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "segmentDir",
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
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "foreignFiles",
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
    "name": "OrphanFilesQuery",
    "selections": (v0/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "OrphanFilesQuery",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "id": "663da8253ed1098b9b39987cae67f63fccd6a299458e60748cded7e247c28cc0",
    "metadata": {},
    "name": "OrphanFilesQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "263272bda65ac18055e748076bbe65b5";

export default node;
