/**
 * @generated SignedSource<<99e8253af69dc4415d5753e037a441a4>>
 * @relayHash 5dbf4ae70856b06882f9dcbfd45dbf82
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 5f32cecc62e2731241d45cfc58959eb6d7b62d74c841c70d02ce292692952831

import { ConcreteRequest } from 'relay-runtime';
export type DramaRecordDestination = "SIMKL" | "%future added value";
export type DramaRecordsQuery$variables = Record<PropertyKey, never>;
export type DramaRecordsQuery$data = {
  readonly dramaRecordSettings: {
    readonly destinations: ReadonlyArray<{
      readonly available: boolean;
      readonly connection: {
        readonly accountName: string;
        readonly connectedAt: string;
        readonly failedRecords: ReadonlyArray<{
          readonly episodeNumber: number;
          readonly id: string;
          readonly programName: string;
          readonly reason: string;
          readonly seasonNumber: number;
          readonly watchedAt: string;
        }>;
        readonly reauthorizationRequired: boolean;
        readonly watchlistError: string | null | undefined;
        readonly watchlistImportedAt: string | null | undefined;
      } | null | undefined;
      readonly destination: DramaRecordDestination;
    }>;
    readonly enabled: boolean;
    readonly thresholdPercent: number;
  };
};
export type DramaRecordsQuery = {
  response: DramaRecordsQuery$data;
  variables: DramaRecordsQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": null,
    "concreteType": "DramaRecordSettings",
    "kind": "LinkedField",
    "name": "dramaRecordSettings",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "enabled",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "thresholdPercent",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "concreteType": "DramaRecordDestinationStatus",
        "kind": "LinkedField",
        "name": "destinations",
        "plural": true,
        "selections": [
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "destination",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "available",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "concreteType": "DramaRecordConnection",
            "kind": "LinkedField",
            "name": "connection",
            "plural": false,
            "selections": [
              {
                "alias": null,
                "args": null,
                "kind": "ScalarField",
                "name": "accountName",
                "storageKey": null
              },
              {
                "alias": null,
                "args": null,
                "kind": "ScalarField",
                "name": "connectedAt",
                "storageKey": null
              },
              {
                "alias": null,
                "args": null,
                "kind": "ScalarField",
                "name": "reauthorizationRequired",
                "storageKey": null
              },
              {
                "alias": null,
                "args": null,
                "kind": "ScalarField",
                "name": "watchlistImportedAt",
                "storageKey": null
              },
              {
                "alias": null,
                "args": null,
                "kind": "ScalarField",
                "name": "watchlistError",
                "storageKey": null
              },
              {
                "alias": null,
                "args": null,
                "concreteType": "DramaFailedRecord",
                "kind": "LinkedField",
                "name": "failedRecords",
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
                    "name": "programName",
                    "storageKey": null
                  },
                  {
                    "alias": null,
                    "args": null,
                    "kind": "ScalarField",
                    "name": "seasonNumber",
                    "storageKey": null
                  },
                  {
                    "alias": null,
                    "args": null,
                    "kind": "ScalarField",
                    "name": "episodeNumber",
                    "storageKey": null
                  },
                  {
                    "alias": null,
                    "args": null,
                    "kind": "ScalarField",
                    "name": "watchedAt",
                    "storageKey": null
                  },
                  {
                    "alias": null,
                    "args": null,
                    "kind": "ScalarField",
                    "name": "reason",
                    "storageKey": null
                  }
                ],
                "storageKey": null
              }
            ],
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
    "argumentDefinitions": [],
    "kind": "Fragment",
    "metadata": null,
    "name": "DramaRecordsQuery",
    "selections": (v0/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "DramaRecordsQuery",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "id": "5f32cecc62e2731241d45cfc58959eb6d7b62d74c841c70d02ce292692952831",
    "metadata": {},
    "name": "DramaRecordsQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "9c72f5bd14865c4c1b42adfa61e49ba0";

export default node;
