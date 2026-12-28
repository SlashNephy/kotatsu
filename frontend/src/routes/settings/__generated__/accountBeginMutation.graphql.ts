/**
 * @generated SignedSource<<cc60fa74eeda22c8d871bf9931b6b56c>>
 * @relayHash 20f391ebfbd5710e049690b3d2dd2e00
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 187f8371f5e38a0ec8d9922a06b673298fc0f65ebaa88d04ecd03a6d8e85e755

import { ConcreteRequest } from 'relay-runtime';
export type AnimeRecordDestination = "ANILIST" | "ANNICT" | "%future added value";
export type accountBeginMutation$variables = {
  destination: AnimeRecordDestination;
};
export type accountBeginMutation$data = {
  readonly beginAnimeRecordConnection: string;
};
export type accountBeginMutation = {
  response: accountBeginMutation$data;
  variables: accountBeginMutation$variables;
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
    "kind": "ScalarField",
    "name": "beginAnimeRecordConnection",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "accountBeginMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "accountBeginMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "187f8371f5e38a0ec8d9922a06b673298fc0f65ebaa88d04ecd03a6d8e85e755",
    "metadata": {},
    "name": "accountBeginMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "d91d69232e17f8fdc721e55944f45ad1";

export default node;
