/**
 * @generated SignedSource<<10e1dc0c578808e155ccd59466b61e11>>
 * @relayHash de9ee8c21d8eabe271029bc645b05846
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 375a0e51b7f224d9b6973286061391d0bd9e66c67ba5372950ca4cdfb3937729

import { ConcreteRequest } from 'relay-runtime';
export type ApiTokensCreateMutation$variables = {
  name: string;
};
export type ApiTokensCreateMutation$data = {
  readonly createApiToken: {
    readonly apiToken: {
      readonly id: string;
    };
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
      },
      {
        "alias": null,
        "args": null,
        "concreteType": "ApiToken",
        "kind": "LinkedField",
        "name": "apiToken",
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
    "id": "375a0e51b7f224d9b6973286061391d0bd9e66c67ba5372950ca4cdfb3937729",
    "metadata": {},
    "name": "ApiTokensCreateMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "371736610d1bfd27094c1a853c978a57";

export default node;
