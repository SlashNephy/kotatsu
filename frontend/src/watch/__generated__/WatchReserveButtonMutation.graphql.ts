/**
 * @generated SignedSource<<75ebae31b5b02864d23137c3037f5448>>
 * @relayHash 12e962add4a15a11a739fa3911a0d9c3
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 4820ffb82cffa6e30c846e4019a21e133235e949171068eb28be36a676bab23c

import { ConcreteRequest } from 'relay-runtime';
export type WatchReserveButtonMutation$variables = {
  program: string;
  reserved: boolean;
};
export type WatchReserveButtonMutation$data = {
  readonly setWatchReservation: {
    readonly id: string;
    readonly watchReserved: boolean;
  };
};
export type WatchReserveButtonMutation = {
  response: WatchReserveButtonMutation$data;
  variables: WatchReserveButtonMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "program"
  },
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "reserved"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "program",
        "variableName": "program"
      },
      {
        "kind": "Variable",
        "name": "reserved",
        "variableName": "reserved"
      }
    ],
    "concreteType": "Program",
    "kind": "LinkedField",
    "name": "setWatchReservation",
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
        "name": "watchReserved",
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
    "name": "WatchReserveButtonMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "WatchReserveButtonMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "4820ffb82cffa6e30c846e4019a21e133235e949171068eb28be36a676bab23c",
    "metadata": {},
    "name": "WatchReserveButtonMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "a339cc897898fc1887fcdc23c2b1b65c";

export default node;
