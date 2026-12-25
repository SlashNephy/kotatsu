/**
 * @generated SignedSource<<91bc3382d2932e7f6cbfc88b6e338ba7>>
 * @relayHash 9a3c5fd9264eb5e79d1a851df5d51d0a
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 3a8331e82defccf9c1a8b9bf85a880f1ae2736187f6e6ddf2764c823e26ecdbc

import { ConcreteRequest } from 'relay-runtime';
export type MissingRecordingsQuery$variables = Record<PropertyKey, never>;
export type MissingRecordingsQuery$data = {
  readonly missingRecordings: ReadonlyArray<{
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
    "id": "3a8331e82defccf9c1a8b9bf85a880f1ae2736187f6e6ddf2764c823e26ecdbc",
    "metadata": {},
    "name": "MissingRecordingsQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "70b0a73b5f7eb800c88a0fec8ad7e556";

export default node;
