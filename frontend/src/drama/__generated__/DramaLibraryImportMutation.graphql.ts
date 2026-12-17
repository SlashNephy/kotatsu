/**
 * @generated SignedSource<<5d050c4828cd56c236b5294b3adc48cc>>
 * @relayHash c4e6d672f0f537ed647c8ed7e9400dc8
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID f8f52c0af5d7d6d7d933b27fcd63f997a01a68509c7a8d2c34d939254e368d59

import { ConcreteRequest } from 'relay-runtime';
export type DramaLibraryImportMutation$variables = Record<PropertyKey, never>;
export type DramaLibraryImportMutation$data = {
  readonly importDramaWatchlist: boolean;
};
export type DramaLibraryImportMutation = {
  response: DramaLibraryImportMutation$data;
  variables: DramaLibraryImportMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": null,
    "kind": "ScalarField",
    "name": "importDramaWatchlist",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": [],
    "kind": "Fragment",
    "metadata": null,
    "name": "DramaLibraryImportMutation",
    "selections": (v0/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "DramaLibraryImportMutation",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "id": "f8f52c0af5d7d6d7d933b27fcd63f997a01a68509c7a8d2c34d939254e368d59",
    "metadata": {},
    "name": "DramaLibraryImportMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "a0aaab92e288eba6f0aaee827ff64ac8";

export default node;
