/**
 * @generated SignedSource<<8fd38f2202c0ca3e6d25351e3bc2b4e5>>
 * @relayHash 1136fd07e90b2913cee7d2ebf5c73eb5
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID dabefd589109f4516737ce14e3650bce3c9f919cd3a3c4623206e691efe9e27f

import { ConcreteRequest } from 'relay-runtime';
export type LiveServiceGuideQuery$variables = {
  from: string;
  services?: ReadonlyArray<string> | null | undefined;
  to: string;
};
export type LiveServiceGuideQuery$data = {
  readonly guide: ReadonlyArray<{
    readonly programs: ReadonlyArray<{
      readonly description: string;
      readonly endAt: string;
      readonly endUndecided: boolean;
      readonly genres: ReadonlyArray<{
        readonly lv1: number;
        readonly lv2: number;
      }>;
      readonly id: string;
      readonly name: string;
      readonly startAt: string;
    }>;
  }>;
};
export type LiveServiceGuideQuery = {
  response: LiveServiceGuideQuery$data;
  variables: LiveServiceGuideQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "from"
},
v1 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "services"
},
v2 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "to"
},
v3 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "from",
        "variableName": "from"
      },
      {
        "kind": "Variable",
        "name": "services",
        "variableName": "services"
      },
      {
        "kind": "Variable",
        "name": "to",
        "variableName": "to"
      }
    ],
    "concreteType": "GuideRow",
    "kind": "LinkedField",
    "name": "guide",
    "plural": true,
    "selections": [
      {
        "alias": null,
        "args": null,
        "concreteType": "Program",
        "kind": "LinkedField",
        "name": "programs",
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
            "name": "name",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "description",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "startAt",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "endAt",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "endUndecided",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "concreteType": "Genre",
            "kind": "LinkedField",
            "name": "genres",
            "plural": true,
            "selections": [
              {
                "alias": null,
                "args": null,
                "kind": "ScalarField",
                "name": "lv1",
                "storageKey": null
              },
              {
                "alias": null,
                "args": null,
                "kind": "ScalarField",
                "name": "lv2",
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
    "argumentDefinitions": [
      (v0/*:: as any*/),
      (v1/*:: as any*/),
      (v2/*:: as any*/)
    ],
    "kind": "Fragment",
    "metadata": null,
    "name": "LiveServiceGuideQuery",
    "selections": (v3/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [
      (v0/*:: as any*/),
      (v2/*:: as any*/),
      (v1/*:: as any*/)
    ],
    "kind": "Operation",
    "name": "LiveServiceGuideQuery",
    "selections": (v3/*:: as any*/)
  },
  "params": {
    "cacheID": "1136fd07e90b2913cee7d2ebf5c73eb5",
    "id": "dabefd589109f4516737ce14e3650bce3c9f919cd3a3c4623206e691efe9e27f",
    "metadata": {},
    "name": "LiveServiceGuideQuery",
    "operationKind": "query",
    "text": "query LiveServiceGuideQuery(\n  $from: Time!\n  $to: Time!\n  $services: [ID!]\n) {\n  guide(from: $from, to: $to, services: $services) {\n    programs {\n      id\n      name\n      description\n      startAt\n      endAt\n      endUndecided\n      genres {\n        lv1\n        lv2\n      }\n    }\n  }\n}\n"
  }
};
})();

(node as any).hash = "6b99d7af0dc4e932b3d035849699c2a8";

export default node;
