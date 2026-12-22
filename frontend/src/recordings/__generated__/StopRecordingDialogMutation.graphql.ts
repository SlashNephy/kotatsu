/**
 * @generated SignedSource<<33366661a4c0508a48f96b79672b2b83>>
 * @relayHash a63b3520c421cd16b78a0ea0377fae42
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID e2102582609d081d93343ef1e0e70d72b4833273b6e6a32b2e6ed58feed70f0a

import { ConcreteRequest } from 'relay-runtime';
export type StopRecordingDialogMutation$variables = {
  id: string;
};
export type StopRecordingDialogMutation$data = {
  readonly deleteReservation: {
    readonly id: string;
    readonly reservation: {
      readonly enabled: boolean;
      readonly id: string;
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
    "id": "e2102582609d081d93343ef1e0e70d72b4833273b6e6a32b2e6ed58feed70f0a",
    "metadata": {},
    "name": "StopRecordingDialogMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "237e3693a8fb0fd592f541fc29f38fd3";

export default node;
