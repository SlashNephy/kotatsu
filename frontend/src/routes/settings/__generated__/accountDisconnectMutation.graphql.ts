/**
 * @generated SignedSource<<3b88c225ca96dc8c0360478d608cfc28>>
 * @relayHash ca680432398abc401b411ccacd4bf778
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID cdd5859b35a6ae92630336affaec3d615a91cc4e17315657c550dfca8e0efe1b

import { ConcreteRequest } from 'relay-runtime';
export type AnimeRecordDestination = "ANILIST" | "ANNICT" | "%future added value";
export type accountDisconnectMutation$variables = {
  destination: AnimeRecordDestination;
};
export type accountDisconnectMutation$data = {
  readonly disconnectAnimeRecord: {
    readonly enabled: boolean;
  };
};
export type accountDisconnectMutation = {
  response: accountDisconnectMutation$data;
  variables: accountDisconnectMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "destination"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "destination",
        "variableName": "destination"
      }
    ],
    "concreteType": "AnimeRecordSettings",
    "kind": "LinkedField",
    "name": "disconnectAnimeRecord",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "enabled",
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
    "name": "accountDisconnectMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "accountDisconnectMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "cdd5859b35a6ae92630336affaec3d615a91cc4e17315657c550dfca8e0efe1b",
    "metadata": {},
    "name": "accountDisconnectMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "2dea000dbe489b0860a4c4c6c0c46319";

export default node;
