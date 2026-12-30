/**
 * @generated SignedSource<<965779b999296048b82d59525415dcd2>>
 * @relayHash e466aaac95bc1f9935c87387748b7e4a
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 204a65a2686fe37c93ebb597ed5016b8d932229f9982dd1d61c0dd7079cd81af

import { ConcreteRequest } from 'relay-runtime';
export type DramaRecordsRetryMutation$variables = {
  id: string;
};
export type DramaRecordsRetryMutation$data = {
  readonly retryDramaRecord: {
    readonly enabled: boolean;
  };
};
export type DramaRecordsRetryMutation = {
  response: DramaRecordsRetryMutation$data;
  variables: DramaRecordsRetryMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "id"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "id",
        "variableName": "id"
      }
    ],
    "concreteType": "DramaRecordSettings",
    "kind": "LinkedField",
    "name": "retryDramaRecord",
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
    "name": "DramaRecordsRetryMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "DramaRecordsRetryMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "204a65a2686fe37c93ebb597ed5016b8d932229f9982dd1d61c0dd7079cd81af",
    "metadata": {},
    "name": "DramaRecordsRetryMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "4a94a89300870906271e31d160de64ad";

export default node;
