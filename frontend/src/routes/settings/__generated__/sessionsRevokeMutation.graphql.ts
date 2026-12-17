/**
 * @generated SignedSource<<65803551f2c38ddd79e05b9e61382c83>>
 * @relayHash 763b9dcd1bb1d59c0d898c8647e9d212
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 196e417fb2b9ff7ec4b7dd5d57b1b4f941927f269ab8e6fe04edff4bc97e7625

import { ConcreteRequest } from 'relay-runtime';
export type sessionsRevokeMutation$variables = {
  id: string;
};
export type sessionsRevokeMutation$data = {
  readonly revokeSession: string;
};
export type sessionsRevokeMutation = {
  response: sessionsRevokeMutation$data;
  variables: sessionsRevokeMutation$variables;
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
    "name": "revokeSession",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "sessionsRevokeMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "sessionsRevokeMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "196e417fb2b9ff7ec4b7dd5d57b1b4f941927f269ab8e6fe04edff4bc97e7625",
    "metadata": {},
    "name": "sessionsRevokeMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "313f9e53e12b589908b8ce8b08ae48fd";

export default node;
