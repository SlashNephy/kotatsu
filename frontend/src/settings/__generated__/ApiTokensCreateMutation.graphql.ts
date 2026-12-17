/**
 * @generated SignedSource<<75a5697e644c39dfc55264804c4a0b26>>
 * @relayHash 56fa98ee9fd0f78f4e02bf2b9c936214
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID beb248d8b703c3c2b8e887d72689d0e9ee5d8b2fb2bdb9b0037444c32575c5a4

import { ConcreteRequest } from 'relay-runtime';
export type ApiTokensCreateMutation$variables = {
  name: string;
};
export type ApiTokensCreateMutation$data = {
  readonly createApiToken: {
    readonly token: string;
  };
};
export type ApiTokensCreateMutation = {
  response: ApiTokensCreateMutation$data;
  variables: ApiTokensCreateMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "name"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "name",
        "variableName": "name"
      }
    ],
    "concreteType": "CreatedApiToken",
    "kind": "LinkedField",
    "name": "createApiToken",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "token",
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
    "name": "ApiTokensCreateMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "ApiTokensCreateMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "cacheID": "56fa98ee9fd0f78f4e02bf2b9c936214",
    "id": "beb248d8b703c3c2b8e887d72689d0e9ee5d8b2fb2bdb9b0037444c32575c5a4",
    "metadata": {},
    "name": "ApiTokensCreateMutation",
    "operationKind": "mutation",
    "text": "mutation ApiTokensCreateMutation(\n  $name: String!\n) {\n  createApiToken(name: $name) {\n    token\n  }\n}\n"
  }
};
})();

(node as any).hash = "5a56f09c421cdf66fe17e33b8987e5cf";

export default node;
