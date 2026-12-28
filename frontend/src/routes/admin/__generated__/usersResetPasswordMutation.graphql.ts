/**
 * @generated SignedSource<<525609dbafd32910a002c7fb41bb0c8e>>
 * @relayHash 1cbad99b030edfd1e04152d34d8dc179
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 5c750fc3cfd731327f0b1885c099659f162c4a8005f19a8ff4dadfac0c4cda48

import { ConcreteRequest } from 'relay-runtime';
export type usersResetPasswordMutation$variables = {
  id: string;
  password: string;
};
export type usersResetPasswordMutation$data = {
  readonly resetUserPassword: {
    readonly id: string;
  };
};
export type usersResetPasswordMutation = {
  response: usersResetPasswordMutation$data;
  variables: usersResetPasswordMutation$variables;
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
    "name": "password"
  }
],
v1 = [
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
        "name": "password",
        "variableName": "password"
      }
    ],
    "concreteType": "User",
    "kind": "LinkedField",
    "name": "resetUserPassword",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "id",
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
    "name": "usersResetPasswordMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "usersResetPasswordMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "5c750fc3cfd731327f0b1885c099659f162c4a8005f19a8ff4dadfac0c4cda48",
    "metadata": {},
    "name": "usersResetPasswordMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "3fdf10ae72c7810a5ce609a827e291f3";

export default node;
