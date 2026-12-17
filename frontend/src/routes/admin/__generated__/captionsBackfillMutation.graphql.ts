/**
 * @generated SignedSource<<d49a6337cb28d602fc95e867ad4a9a5d>>
 * @relayHash fabca470a3ce0765e1f919dce9b2dca0
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 9ff5d048e3bf6c9452487bd449635b1a5cbae0223ab549b1d0630efe34dd344f

import { ConcreteRequest } from 'relay-runtime';
export type captionsBackfillMutation$variables = Record<PropertyKey, never>;
export type captionsBackfillMutation$data = {
  readonly extractARIBCaptions: number;
};
export type captionsBackfillMutation = {
  response: captionsBackfillMutation$data;
  variables: captionsBackfillMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": null,
    "kind": "ScalarField",
    "name": "extractARIBCaptions",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": [],
    "kind": "Fragment",
    "metadata": null,
    "name": "captionsBackfillMutation",
    "selections": (v0/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "captionsBackfillMutation",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "cacheID": "fabca470a3ce0765e1f919dce9b2dca0",
    "id": "9ff5d048e3bf6c9452487bd449635b1a5cbae0223ab549b1d0630efe34dd344f",
    "metadata": {},
    "name": "captionsBackfillMutation",
    "operationKind": "mutation",
    "text": "mutation captionsBackfillMutation {\n  extractARIBCaptions\n}\n"
  }
};
})();

(node as any).hash = "71917832100ca5af81916e1096fb0ae5";

export default node;
