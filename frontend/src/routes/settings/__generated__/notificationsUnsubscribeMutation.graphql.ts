/**
 * @generated SignedSource<<53694003923dc4848f4c7b5a996936c2>>
 * @relayHash 58e480f086c8de37beb06a7ec7a83af0
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 059b3252a901a3672dfbd2b5e0bf05a719b3c5a75a31393e91f549af48c57051

import { ConcreteRequest } from 'relay-runtime';
export type notificationsUnsubscribeMutation$variables = {
  endpoint: string;
};
export type notificationsUnsubscribeMutation$data = {
  readonly unsubscribeWebPush: boolean;
};
export type notificationsUnsubscribeMutation = {
  response: notificationsUnsubscribeMutation$data;
  variables: notificationsUnsubscribeMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "endpoint"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "endpoint",
        "variableName": "endpoint"
      }
    ],
    "kind": "ScalarField",
    "name": "unsubscribeWebPush",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "notificationsUnsubscribeMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "notificationsUnsubscribeMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "cacheID": "58e480f086c8de37beb06a7ec7a83af0",
    "id": "059b3252a901a3672dfbd2b5e0bf05a719b3c5a75a31393e91f549af48c57051",
    "metadata": {},
    "name": "notificationsUnsubscribeMutation",
    "operationKind": "mutation",
    "text": "mutation notificationsUnsubscribeMutation(\n  $endpoint: String!\n) {\n  unsubscribeWebPush(endpoint: $endpoint)\n}\n"
  }
};
})();

(node as any).hash = "92dee5c94b50cbbdc5b9bd282b259292";

export default node;
