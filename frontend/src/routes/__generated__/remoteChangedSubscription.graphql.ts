/**
 * @generated SignedSource<<dffd1eb395cf30a76c44ea763c8c998c>>
 * @relayHash 1076777446071b6cc91fe57273a2a4c4
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID ccafbc2080d5f34ee0724a998d24ea917df1d8094670cd2c5fe7c84c6ae22d94

import { ConcreteRequest } from 'relay-runtime';
export type remoteChangedSubscription$variables = Record<PropertyKey, never>;
export type remoteChangedSubscription$data = {
  readonly playersChanged: number;
};
export type remoteChangedSubscription = {
  response: remoteChangedSubscription$data;
  variables: remoteChangedSubscription$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": null,
    "kind": "ScalarField",
    "name": "playersChanged",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": [],
    "kind": "Fragment",
    "metadata": null,
    "name": "remoteChangedSubscription",
    "selections": (v0/*:: as any*/),
    "type": "Subscription",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "remoteChangedSubscription",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "id": "ccafbc2080d5f34ee0724a998d24ea917df1d8094670cd2c5fe7c84c6ae22d94",
    "metadata": {},
    "name": "remoteChangedSubscription",
    "operationKind": "subscription",
    "text": null
  }
};
})();

(node as any).hash = "8c13421a4e15975951713d1937e874f1";

export default node;
