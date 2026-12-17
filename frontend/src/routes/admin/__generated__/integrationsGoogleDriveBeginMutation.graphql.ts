/**
 * @generated SignedSource<<79951981a0b10e0266f84230770c1de2>>
 * @relayHash 201d5be598cd14554813fbeb71c74e6a
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID e18cf513a6eaf9f56518689b1f6ec26a9e517e37b62014f83461bd8a452c6c78

import { ConcreteRequest } from 'relay-runtime';
export type integrationsGoogleDriveBeginMutation$variables = Record<PropertyKey, never>;
export type integrationsGoogleDriveBeginMutation$data = {
  readonly beginGoogleDriveConnection: string;
};
export type integrationsGoogleDriveBeginMutation = {
  response: integrationsGoogleDriveBeginMutation$data;
  variables: integrationsGoogleDriveBeginMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": null,
    "kind": "ScalarField",
    "name": "beginGoogleDriveConnection",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": [],
    "kind": "Fragment",
    "metadata": null,
    "name": "integrationsGoogleDriveBeginMutation",
    "selections": (v0/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "integrationsGoogleDriveBeginMutation",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "cacheID": "201d5be598cd14554813fbeb71c74e6a",
    "id": "e18cf513a6eaf9f56518689b1f6ec26a9e517e37b62014f83461bd8a452c6c78",
    "metadata": {},
    "name": "integrationsGoogleDriveBeginMutation",
    "operationKind": "mutation",
    "text": "mutation integrationsGoogleDriveBeginMutation {\n  beginGoogleDriveConnection\n}\n"
  }
};
})();

(node as any).hash = "3f8cd98fcf411fbff0357bdea9aa6f40";

export default node;
