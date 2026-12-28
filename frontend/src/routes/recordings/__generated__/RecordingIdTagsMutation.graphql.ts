/**
 * @generated SignedSource<<92d4fe2d2ec944266ef9daada9e1e0e2>>
 * @relayHash 5a2b4b18e7f4e8485fe41f612759683f
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 551b67c01f1e989f013c9ebb95c5f1fd518fec87095cc8bbe0aa6851d18a112a

import { ConcreteRequest } from 'relay-runtime';
export type RecordingIdTagsMutation$variables = {
  id: string;
  tags: ReadonlyArray<string>;
};
export type RecordingIdTagsMutation$data = {
  readonly setRecordingTags: {
    readonly id: string;
    readonly tags: ReadonlyArray<{
      readonly id: string;
      readonly name: string;
    }>;
  };
};
export type RecordingIdTagsMutation = {
  response: RecordingIdTagsMutation$data;
  variables: RecordingIdTagsMutation$variables;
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
    "name": "tags"
  }
],
v1 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "id",
  "storageKey": null
},
v2 = [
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
        "name": "tags",
        "variableName": "tags"
      }
    ],
    "concreteType": "Recording",
    "kind": "LinkedField",
    "name": "setRecordingTags",
    "plural": false,
    "selections": [
      (v1/*:: as any*/),
      {
        "alias": null,
        "args": null,
        "concreteType": "Tag",
        "kind": "LinkedField",
        "name": "tags",
        "plural": true,
        "selections": [
          (v1/*:: as any*/),
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "name",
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
    "name": "RecordingIdTagsMutation",
    "selections": (v2/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "RecordingIdTagsMutation",
    "selections": (v2/*:: as any*/)
  },
  "params": {
    "id": "551b67c01f1e989f013c9ebb95c5f1fd518fec87095cc8bbe0aa6851d18a112a",
    "metadata": {},
    "name": "RecordingIdTagsMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "39d8eff350fb0afb09956679a2d4d943";

export default node;
