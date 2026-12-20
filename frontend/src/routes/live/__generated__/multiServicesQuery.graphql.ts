/**
 * @generated SignedSource<<30a8fb0760517864a4f9594b4e990bdb>>
 * @relayHash 0bfdf8c9b117ee683e582bb943e12686
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 436814261b5f1635a54afb4bfc7cb2be3fa2032c411e8ae02b5a6619e5117972

import { ConcreteRequest } from 'relay-runtime';
export type multiServicesQuery$variables = Record<PropertyKey, never>;
export type multiServicesQuery$data = {
  readonly services: ReadonlyArray<{
    readonly id: string;
    readonly name: string;
  }>;
};
export type multiServicesQuery = {
  response: multiServicesQuery$data;
  variables: multiServicesQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": null,
    "concreteType": "Service",
    "kind": "LinkedField",
    "name": "services",
    "plural": true,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "id",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "name",
        "storageKey": null
      }
    ],
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": [],
    "kind": "Fragment",
    "metadata": null,
    "name": "multiServicesQuery",
    "selections": (v0/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "multiServicesQuery",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "id": "436814261b5f1635a54afb4bfc7cb2be3fa2032c411e8ae02b5a6619e5117972",
    "metadata": {},
    "name": "multiServicesQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "3ade3df2c795e02a2d6b41d15a6889a8";

export default node;
