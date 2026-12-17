/**
 * @generated SignedSource<<2290fce6fa66bac955db27dc1c8923a8>>
 * @relayHash f35f07db4409f658101b59f5e48f7020
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 07d4bc4a37938e836da6a067bcf5439b54a9923f1627db9d84026451ba174468

import { ConcreteRequest } from 'relay-runtime';
export type timeZoneQuery$variables = Record<PropertyKey, never>;
export type timeZoneQuery$data = {
  readonly timeZone: string;
};
export type timeZoneQuery = {
  response: timeZoneQuery$data;
  variables: timeZoneQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": null,
    "kind": "ScalarField",
    "name": "timeZone",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": [],
    "kind": "Fragment",
    "metadata": null,
    "name": "timeZoneQuery",
    "selections": (v0/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "timeZoneQuery",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "id": "07d4bc4a37938e836da6a067bcf5439b54a9923f1627db9d84026451ba174468",
    "metadata": {},
    "name": "timeZoneQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "e988f824c5d78a88f632b21049188a01";

export default node;
