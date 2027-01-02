/**
 * @generated SignedSource<<865a1f5ef314622c10973cfbdeb1ed14>>
 * @relayHash 89f7a18375530a9ebd4363b2070dad17
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 8f489685e77c96a1acac0884d02a9fc8c2e570446e46b7ff62f081aa1ea2d5e0

import { ConcreteRequest } from 'relay-runtime';
export type PromoteButtonMutation$variables = {
  serviceId: string;
  startAt: string;
};
export type PromoteButtonMutation$data = {
  readonly promoteTimeshiftProgram: {
    readonly recording: {
      readonly id: string;
    } | null | undefined;
    readonly reservation: {
      readonly id: string;
    } | null | undefined;
  };
};
export type PromoteButtonMutation = {
  response: PromoteButtonMutation$data;
  variables: PromoteButtonMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "serviceId"
  },
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "startAt"
  }
],
v1 = [
  {
    "alias": null,
    "args": null,
    "kind": "ScalarField",
    "name": "id",
    "storageKey": null
  }
],
v2 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "serviceId",
        "variableName": "serviceId"
      },
      {
        "kind": "Variable",
        "name": "startAt",
        "variableName": "startAt"
      }
    ],
    "concreteType": "TimeshiftPromotion",
    "kind": "LinkedField",
    "name": "promoteTimeshiftProgram",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "concreteType": "Recording",
        "kind": "LinkedField",
        "name": "recording",
        "plural": false,
        "selections": (v1/*:: as any*/),
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "concreteType": "Reservation",
        "kind": "LinkedField",
        "name": "reservation",
        "plural": false,
        "selections": (v1/*:: as any*/),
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
    "name": "PromoteButtonMutation",
    "selections": (v2/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "PromoteButtonMutation",
    "selections": (v2/*:: as any*/)
  },
  "params": {
    "id": "8f489685e77c96a1acac0884d02a9fc8c2e570446e46b7ff62f081aa1ea2d5e0",
    "metadata": {},
    "name": "PromoteButtonMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "ba99026e1dc79bd8c5a08a621c4b6363";

export default node;
