/**
 * @generated SignedSource<<e86d0922168b22998de4b0924fb786ea>>
 * @relayHash f8c2931ddacfaf45382385d34883b1a2
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 03a72a8359875256800f5195fcbdc55199e234f0f44d804635fffcf0b469a853

import { ConcreteRequest } from 'relay-runtime';
export type timeshiftCaptionServicesQuery$variables = Record<PropertyKey, never>;
export type timeshiftCaptionServicesQuery$data = {
  readonly timeshiftServices: ReadonlyArray<{
    readonly id: string;
    readonly logoUrl: string | null | undefined;
    readonly name: string;
  }>;
};
export type timeshiftCaptionServicesQuery = {
  response: timeshiftCaptionServicesQuery$data;
  variables: timeshiftCaptionServicesQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": null,
    "concreteType": "Service",
    "kind": "LinkedField",
    "name": "timeshiftServices",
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
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "logoUrl",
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
    "name": "timeshiftCaptionServicesQuery",
    "selections": (v0/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "timeshiftCaptionServicesQuery",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "id": "03a72a8359875256800f5195fcbdc55199e234f0f44d804635fffcf0b469a853",
    "metadata": {},
    "name": "timeshiftCaptionServicesQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "4948d638992143b6fd071e86db8c5b7e";

export default node;
