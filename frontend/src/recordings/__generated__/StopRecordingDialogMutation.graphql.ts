/**
 * @generated SignedSource<<2a9e734ef7fb4e58df12bbfd522b2829>>
 * @relayHash b49fba5fed1c2c9df6072d8aee8c42d2
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 61a6ea2d895039ca22a4d59b4fbe6900256759c38ecb6926bf1b92fd81d944c2

import { ConcreteRequest } from 'relay-runtime';
export type ReservationKind = "PROGRAM" | "RULE" | "TIME" | "%future added value";
export type StopRecordingDialogMutation$variables = {
  id: string;
};
export type StopRecordingDialogMutation$data = {
  readonly deleteReservation: {
    readonly id: string;
    readonly reservation: {
      readonly enabled: boolean;
      readonly id: string;
      readonly kind: ReservationKind;
    } | null | undefined;
  };
};
export type StopRecordingDialogMutation = {
  response: StopRecordingDialogMutation$data;
  variables: StopRecordingDialogMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "id"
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
      }
    ],
    "concreteType": "DeleteReservationPayload",
    "kind": "LinkedField",
    "name": "deleteReservation",
    "plural": false,
    "selections": [
      (v1/*:: as any*/),
      {
        "alias": null,
        "args": null,
        "concreteType": "Reservation",
        "kind": "LinkedField",
        "name": "reservation",
        "plural": false,
        "selections": [
          (v1/*:: as any*/),
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "kind",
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
    ],
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "StopRecordingDialogMutation",
    "selections": (v2/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "StopRecordingDialogMutation",
    "selections": (v2/*:: as any*/)
  },
  "params": {
    "id": "61a6ea2d895039ca22a4d59b4fbe6900256759c38ecb6926bf1b92fd81d944c2",
    "metadata": {},
    "name": "StopRecordingDialogMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "e1102e3d34cd974c94b4030b6ebd43b9";

export default node;
