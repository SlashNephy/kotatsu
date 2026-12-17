/**
 * @generated SignedSource<<075b774ecea73d705350de132045cc34>>
 * @relayHash f8e6ebdad831aa6db84a8a8e0dc34ad8
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID fc43374785219a35ed8f2eeb4ee78e6196646c503d9b51301a13ec30c542fce9

import { ConcreteRequest } from 'relay-runtime';
export type NotificationListMarkReadMutation$variables = {
  ids: ReadonlyArray<string>;
};
export type NotificationListMarkReadMutation$data = {
  readonly markNotificationsRead: number;
};
export type NotificationListMarkReadMutation = {
  response: NotificationListMarkReadMutation$data;
  variables: NotificationListMarkReadMutation$variables;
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
        "kind": "Variable",
        "name": "ids",
        "variableName": "ids"
      }
    ],
    "kind": "ScalarField",
    "name": "markNotificationsRead",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "NotificationListMarkReadMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "NotificationListMarkReadMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "fc43374785219a35ed8f2eeb4ee78e6196646c503d9b51301a13ec30c542fce9",
    "metadata": {},
    "name": "NotificationListMarkReadMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "1f19023cbcf7d5c7d79cf5b523b22d1c";

export default node;
