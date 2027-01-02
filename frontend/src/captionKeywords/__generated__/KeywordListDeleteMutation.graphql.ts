/**
 * @generated SignedSource<<85a5283c710f91672cb2f36b76dd8a3b>>
 * @relayHash 92b3846484b84dedd3c7e7ff9f5140f5
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID f3db41928e33e75a1b27c6b8b27146ad11c996094126e75f5776db89f25be567

import { ConcreteRequest } from 'relay-runtime';
export type KeywordListDeleteMutation$variables = {
  id: string;
};
export type KeywordListDeleteMutation$data = {
  readonly deleteCaptionKeyword: string;
};
export type KeywordListDeleteMutation = {
  response: KeywordListDeleteMutation$data;
  variables: KeywordListDeleteMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "id"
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
      }
    ],
    "kind": "ScalarField",
    "name": "deleteCaptionKeyword",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "KeywordListDeleteMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "KeywordListDeleteMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "f3db41928e33e75a1b27c6b8b27146ad11c996094126e75f5776db89f25be567",
    "metadata": {},
    "name": "KeywordListDeleteMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "35fa5ff3eba096d0736b1c8b19fd38ee";

export default node;
