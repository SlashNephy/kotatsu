/**
 * @generated SignedSource<<f9851f02e17cda75b212e30fc1bbdd8d>>
 * @relayHash 6fca319d2a00cd023222cb699e2035b1
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID cccac8d4ed7b8b4ba7d4687504b897609598a6dbf529ed55f15e9f2de39ede42

import { ConcreteRequest } from 'relay-runtime';
export type MissingRecordingsQuery$variables = Record<PropertyKey, never>;
export type MissingRecordingsQuery$data = {
  readonly missingRecordings: ReadonlyArray<{
    readonly deletesRecording: boolean;
    readonly missingSegments: number;
    readonly recording: {
      readonly id: string;
      readonly name: string;
      readonly protected: boolean;
      readonly recordedFrom: string;
    };
    readonly segments: number;
  }>;
  readonly missingRecordingsUnavailablePools: ReadonlyArray<string>;
};
export type MissingRecordingsQuery = {
  response: MissingRecordingsQuery$data;
  variables: MissingRecordingsQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": null,
    "concreteType": "MissingRecording",
    "kind": "LinkedField",
    "name": "missingRecordings",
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
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "protected",
            "storageKey": null
          }
        ],
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "segments",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "missingSegments",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "deletesRecording",
        "storageKey": null
      }
    ],
    "storageKey": null
  },
  {
    "alias": null,
    "args": null,
    "kind": "ScalarField",
    "name": "missingRecordingsUnavailablePools",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": [],
    "kind": "Fragment",
    "metadata": null,
    "name": "MissingRecordingsQuery",
    "selections": (v0/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "MissingRecordingsQuery",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "id": "cccac8d4ed7b8b4ba7d4687504b897609598a6dbf529ed55f15e9f2de39ede42",
    "metadata": {},
    "name": "MissingRecordingsQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "235f7c6ffed2d4407df8aa80d862d721";

export default node;
