/**
 * @generated SignedSource<<ac3a3c1ccd47b8ac579c759bb9d042a0>>
 * @relayHash 1f7af64cb02030864501e4ad3a4b37a9
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 33b88af33bfb39df508bf50500e626360ef05518c2c4f173558cbe8bbfefa928

import { ConcreteRequest } from 'relay-runtime';
export type usePausedTimeshiftMutation$variables = {
  serviceId: string;
};
export type usePausedTimeshiftMutation$data = {
  readonly extendTimeshiftWatch: boolean;
};
export type usePausedTimeshiftMutation = {
  response: usePausedTimeshiftMutation$data;
  variables: usePausedTimeshiftMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "serviceId"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "serviceId",
        "variableName": "serviceId"
      }
    ],
    "kind": "ScalarField",
    "name": "extendTimeshiftWatch",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "usePausedTimeshiftMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "usePausedTimeshiftMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "33b88af33bfb39df508bf50500e626360ef05518c2c4f173558cbe8bbfefa928",
    "metadata": {},
    "name": "usePausedTimeshiftMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "437f6951c1d52f377c212a9a56d41e94";

export default node;
