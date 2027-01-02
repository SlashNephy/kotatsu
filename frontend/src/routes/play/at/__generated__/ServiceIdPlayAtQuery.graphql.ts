/**
 * @generated SignedSource<<6887bb08da0407003c8a1303224a04e0>>
 * @relayHash bfe48d61b40717e48e2af64c24569356
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 8893cfe9e1bf20e2507111662186b71ebf6e9951ad322d2de732ab4f9a6c1d29

import { ConcreteRequest } from 'relay-runtime';
export type ServiceIdPlayAtQuery$variables = {
  at: string;
  serviceId: string;
};
export type ServiceIdPlayAtQuery$data = {
  readonly broadcastPlayback: {
    readonly recording: {
      readonly gaps: ReadonlyArray<{
        readonly from: string;
        readonly removedSeconds: number;
        readonly to: string;
      }>;
      readonly id: string;
      readonly recordedFrom: string;
    } | null | undefined;
    readonly timeshiftProgram: {
      readonly startAt: string;
    } | null | undefined;
  };
};
export type ServiceIdPlayAtQuery = {
  response: ServiceIdPlayAtQuery$data;
  variables: ServiceIdPlayAtQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "at"
},
v1 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "serviceId"
},
v2 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "at",
        "variableName": "at"
      },
      {
        "kind": "Variable",
        "name": "serviceId",
        "variableName": "serviceId"
      }
    ],
    "concreteType": "BroadcastPlayback",
    "kind": "LinkedField",
    "name": "broadcastPlayback",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "concreteType": "Recording",
        "kind": "LinkedField",
        "name": "recording",
        "plural": false,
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
            "name": "recordedFrom",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "concreteType": "RecordingGap",
            "kind": "LinkedField",
            "name": "gaps",
            "plural": true,
            "selections": [
              {
                "alias": null,
                "args": null,
                "kind": "ScalarField",
                "name": "from",
                "storageKey": null
              },
              {
                "alias": null,
                "args": null,
                "kind": "ScalarField",
                "name": "to",
                "storageKey": null
              },
              {
                "alias": null,
                "args": null,
                "kind": "ScalarField",
                "name": "removedSeconds",
                "storageKey": null
              }
            ],
            "storageKey": null
          }
        ],
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "concreteType": "TimeshiftProgram",
        "kind": "LinkedField",
        "name": "timeshiftProgram",
        "plural": false,
        "selections": [
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "startAt",
            "storageKey": null
          }
        ],
        "storageKey": null
      }
    ],
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": [
      (v0/*:: as any*/),
      (v1/*:: as any*/)
    ],
    "kind": "Fragment",
    "metadata": null,
    "name": "ServiceIdPlayAtQuery",
    "selections": (v2/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [
      (v1/*:: as any*/),
      (v0/*:: as any*/)
    ],
    "kind": "Operation",
    "name": "ServiceIdPlayAtQuery",
    "selections": (v2/*:: as any*/)
  },
  "params": {
    "id": "8893cfe9e1bf20e2507111662186b71ebf6e9951ad322d2de732ab4f9a6c1d29",
    "metadata": {},
    "name": "ServiceIdPlayAtQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "662a47c5697d006ba12d644e04951231";

export default node;
