/**
 * @generated SignedSource<<6d68afa6bd46f8425983dfef2c9451da>>
 * @relayHash 5340d7bd4de3335e8a9ae9e9d3098f7a
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID cae65ba8186b0b3dfa2989467b5c89013f4327e8a12ca99315d61a6bf7990cf4

import { ConcreteRequest } from 'relay-runtime';
export type RecordAnimeEpisodesInput = {
  episode?: number | null | undefined;
  program?: string | null | undefined;
  recording?: string | null | undefined;
  tid?: number | null | undefined;
  title?: string | null | undefined;
};
export type RecordAnimeButtonMutation$variables = {
  input: RecordAnimeEpisodesInput;
};
export type RecordAnimeButtonMutation$data = {
  readonly recordAnimeEpisodesNow: {
    readonly destinations: ReadonlyArray<{
      readonly destination: string;
      readonly failed: number;
      readonly queued: number;
      readonly reason: string | null | undefined;
      readonly recorded: number;
    }>;
  };
};
export type RecordAnimeButtonMutation = {
  response: RecordAnimeButtonMutation$data;
  variables: RecordAnimeButtonMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "input"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "input",
        "variableName": "input"
      }
    ],
    "concreteType": "AnimeManualRecordResult",
    "kind": "LinkedField",
    "name": "recordAnimeEpisodesNow",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "concreteType": "AnimeManualRecordDestination",
        "kind": "LinkedField",
        "name": "destinations",
        "plural": true,
        "selections": [
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "destination",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "recorded",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "failed",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "queued",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "reason",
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
    "name": "RecordAnimeButtonMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "RecordAnimeButtonMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "cae65ba8186b0b3dfa2989467b5c89013f4327e8a12ca99315d61a6bf7990cf4",
    "metadata": {},
    "name": "RecordAnimeButtonMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "b7d8f0f583afb68f5163528093f899ca";

export default node;
