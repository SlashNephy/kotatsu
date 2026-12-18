/**
 * @generated SignedSource<<db14b15c47141b49c794681aa7088c68>>
 * @relayHash e39b0faed8338e9c0ed0526e376d6fca
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID a206752d64a2ed0a9ed8cffbe209a425417a450182790b463299f3672adc6c1c

import { ConcreteRequest } from 'relay-runtime';
export type reservationsConflictsReservationIdDisableMutation$variables = {
  ids: ReadonlyArray<string>;
};
export type reservationsConflictsReservationIdDisableMutation$data = {
  readonly setReservationsEnabled: {
    readonly processed: number;
    readonly skipped: number;
  };
};
export type reservationsConflictsReservationIdDisableMutation = {
  response: reservationsConflictsReservationIdDisableMutation$data;
  variables: reservationsConflictsReservationIdDisableMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "ids"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Literal",
        "name": "enabled",
        "value": false
      },
      {
        "kind": "Variable",
        "name": "ids",
        "variableName": "ids"
      }
    ],
    "concreteType": "BulkOperationPayload",
    "kind": "LinkedField",
    "name": "setReservationsEnabled",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "processed",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "skipped",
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
    "name": "reservationsConflictsReservationIdDisableMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "reservationsConflictsReservationIdDisableMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "a206752d64a2ed0a9ed8cffbe209a425417a450182790b463299f3672adc6c1c",
    "metadata": {},
    "name": "reservationsConflictsReservationIdDisableMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "910f62bb386330ba832ac1122ac99e37";

export default node;
