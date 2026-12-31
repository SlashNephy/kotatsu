/**
 * @generated SignedSource<<25b55a67117d81a58a2d65dd13396df9>>
 * @relayHash 32397aac2072b98c5c65e1cbc1de6436
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID a0d01e7fdc2008e8d666971ccb491d4353e200da800235af24d7a6f230fe8d6a

import { ConcreteRequest } from 'relay-runtime';
export type AlternativeBroadcastsReserveMutation$variables = {
  program: string;
};
export type AlternativeBroadcastsReserveMutation$data = {
  readonly createProgramReservation: {
    readonly enabled: boolean;
    readonly id: string;
  };
};
export type AlternativeBroadcastsReserveMutation = {
  response: AlternativeBroadcastsReserveMutation$data;
  variables: AlternativeBroadcastsReserveMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "program"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "fields": [
          {
            "kind": "Variable",
            "name": "program",
            "variableName": "program"
          }
        ],
        "kind": "ObjectValue",
        "name": "input"
      }
    ],
    "concreteType": "Reservation",
    "kind": "LinkedField",
    "name": "createProgramReservation",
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
        "name": "enabled",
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
    "name": "AlternativeBroadcastsReserveMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "AlternativeBroadcastsReserveMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "a0d01e7fdc2008e8d666971ccb491d4353e200da800235af24d7a6f230fe8d6a",
    "metadata": {},
    "name": "AlternativeBroadcastsReserveMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "136895c38492ab1f7ac4f6cd23cb8314";

export default node;
