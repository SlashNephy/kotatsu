/**
 * @generated SignedSource<<02533f4bcae1e2db3c1a5b7e7f51bece>>
 * @relayHash 7c37254b0b1fa26d5b15a97653225fa2
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 3920d91542b18aeedff732d57b6c178c61655ed0c3eccc933393f8b51c80c2f5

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
    "id": "3920d91542b18aeedff732d57b6c178c61655ed0c3eccc933393f8b51c80c2f5",
    "metadata": {},
    "name": "MissingRecordingsQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "f4059c42a172acad92d03234f4f693fe";

export default node;
