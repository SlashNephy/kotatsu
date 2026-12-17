/**
 * @generated SignedSource<<3ca5349617a89852420145774f0edb28>>
 * @relayHash 7c46b8b03eb849e90b463e8034b9157f
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 01cb3525829ba72ead9a48c541f71146b47a6b78e6d38fc405d377c497168a4f

import { ConcreteRequest } from 'relay-runtime';
export type serverClockQuery$variables = Record<PropertyKey, never>;
export type serverClockQuery$data = {
  readonly serverTime: string;
};
export type serverClockQuery = {
  response: serverClockQuery$data;
  variables: serverClockQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": null,
    "kind": "ScalarField",
    "name": "serverTime",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": [],
    "kind": "Fragment",
    "metadata": null,
    "name": "serverClockQuery",
    "selections": (v0/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "serverClockQuery",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "cacheID": "7c46b8b03eb849e90b463e8034b9157f",
    "id": "01cb3525829ba72ead9a48c541f71146b47a6b78e6d38fc405d377c497168a4f",
    "metadata": {},
    "name": "serverClockQuery",
    "operationKind": "query",
    "text": "query serverClockQuery {\n  serverTime\n}\n"
  }
};
})();

(node as any).hash = "503d93928babb881840dcb1151cb8f85";

export default node;
