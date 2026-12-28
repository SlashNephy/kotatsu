/**
 * @generated SignedSource<<c7b255b1a3988f116d1d188dd8da0978>>
 * @relayHash 7779086d87e27cfb88886403708ded91
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID d6c2e90bae785bbbc11825f37e7b1c0495885a315a4148218168b8c449a44e8f

import { ConcreteRequest } from 'relay-runtime';
export type ReservationKind = "PROGRAM" | "RULE" | "TIME" | "%future added value";
export type reservationsDeleteMutation$variables = {
  id: string;
};
export type reservationsDeleteMutation$data = {
  readonly deleteReservation: {
    readonly id: string;
    readonly reservation: {
      readonly enabled: boolean;
      readonly id: string;
      readonly kind: ReservationKind;
    } | null | undefined;
  };
};
export type reservationsDeleteMutation = {
  response: reservationsDeleteMutation$data;
  variables: reservationsDeleteMutation$variables;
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
    "name": "reservationsDeleteMutation",
    "selections": (v2/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "reservationsDeleteMutation",
    "selections": (v2/*:: as any*/)
  },
  "params": {
    "id": "d6c2e90bae785bbbc11825f37e7b1c0495885a315a4148218168b8c449a44e8f",
    "metadata": {},
    "name": "reservationsDeleteMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "db1f233938c89b1e0e287760df931bfc";

export default node;
