/**
 * @generated SignedSource<<42423add70be03d853d1082744f6df2a>>
 * @relayHash 5f5b191c0da51af06f41f61103d955f7
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID b9ce482df44b4944a5ee156d686f96599f89cc34c14b4968065fd1e775b365c1

import { ConcreteRequest } from 'relay-runtime';
export type DeletionCandidatesQuery$variables = {
  first: number;
  poolId: string;
};
export type DeletionCandidatesQuery$data = {
  readonly deletionCandidates: ReadonlyArray<{
    readonly recording: {
      readonly id: string;
      readonly name: string;
      readonly recordedFrom: string;
    };
    readonly size: number;
  }>;
};
export type DeletionCandidatesQuery = {
  response: DeletionCandidatesQuery$data;
  variables: DeletionCandidatesQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "first"
},
v1 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "poolId"
},
v2 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "first",
        "variableName": "first"
      },
      {
        "kind": "Variable",
        "name": "poolId",
        "variableName": "poolId"
      }
    ],
    "concreteType": "DeletionCandidate",
    "kind": "LinkedField",
    "name": "deletionCandidates",
    "plural": true,
    "selections": [
      {
        "alias": null,
        "args": null,
        "concreteType": "Recording",
        "kind": "LinkedField",
        "name": "recording",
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
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "recordedFrom",
            "storageKey": null
          }
        ],
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "size",
        "storageKey": null
      }
    ],
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": [
      (v0/*:: as any*/),
      (v1/*:: as any*/)
    ],
    "kind": "Fragment",
    "metadata": null,
    "name": "DeletionCandidatesQuery",
    "selections": (v2/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [
      (v1/*:: as any*/),
      (v0/*:: as any*/)
    ],
    "kind": "Operation",
    "name": "DeletionCandidatesQuery",
    "selections": (v2/*:: as any*/)
  },
  "params": {
    "id": "b9ce482df44b4944a5ee156d686f96599f89cc34c14b4968065fd1e775b365c1",
    "metadata": {},
    "name": "DeletionCandidatesQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "02a1189c84f64d5fe4f094dd212fc6ac";

export default node;
