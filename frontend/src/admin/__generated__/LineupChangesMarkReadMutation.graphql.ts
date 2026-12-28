/**
 * @generated SignedSource<<6ef8da140120b054f43795cd1ce0b5ad>>
 * @relayHash 65ccd57dac7146b71e3586ef1b8de486
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID efdaa2e3fe983d9fcfcbaf3190ee5a0562af744144f1016ab7fff14fff71d5b6

import { ConcreteRequest } from 'relay-runtime';
export type LineupChangesMarkReadMutation$variables = {
  ids: ReadonlyArray<string>;
};
export type LineupChangesMarkReadMutation$data = {
  readonly markNotificationsRead: number;
};
export type LineupChangesMarkReadMutation = {
  response: LineupChangesMarkReadMutation$data;
  variables: LineupChangesMarkReadMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "ids"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "ids",
        "variableName": "ids"
      }
    ],
    "kind": "ScalarField",
    "name": "markNotificationsRead",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "LineupChangesMarkReadMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "LineupChangesMarkReadMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "efdaa2e3fe983d9fcfcbaf3190ee5a0562af744144f1016ab7fff14fff71d5b6",
    "metadata": {},
    "name": "LineupChangesMarkReadMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "db71f3f18a38f3bab473f5260322789c";

export default node;
