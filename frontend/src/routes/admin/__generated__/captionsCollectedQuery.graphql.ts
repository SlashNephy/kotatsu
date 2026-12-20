/**
 * @generated SignedSource<<f88de6aa90056020a58df429cd0842c0>>
 * @relayHash 4ca6c59d2f2f5ea439388f4acb322d95
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 85148d2733c88996e395c60d1eb5578346e5ca0b317885668fcf9a705863fb17

import { ConcreteRequest } from 'relay-runtime';
export type captionsCollectedQuery$variables = Record<PropertyKey, never>;
export type captionsCollectedQuery$data = {
  readonly unknownDrcs: ReadonlyArray<{
    readonly depth: number;
    readonly firstRecordingId: string | null | undefined;
    readonly height: number;
    readonly lastSeenAt: string;
    readonly md5: string;
    readonly occurrences: number;
    readonly pattern: string;
    readonly width: number;
  }>;
};
export type captionsCollectedQuery = {
  response: captionsCollectedQuery$data;
  variables: captionsCollectedQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": null,
    "concreteType": "UnknownDrcs",
    "kind": "LinkedField",
    "name": "unknownDrcs",
    "plural": true,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "md5",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "width",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "height",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "depth",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "pattern",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "occurrences",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "lastSeenAt",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "firstRecordingId",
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
    "name": "captionsCollectedQuery",
    "selections": (v0/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "captionsCollectedQuery",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "id": "85148d2733c88996e395c60d1eb5578346e5ca0b317885668fcf9a705863fb17",
    "metadata": {},
    "name": "captionsCollectedQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "7a8b463680615582831fe890186db47f";

export default node;
