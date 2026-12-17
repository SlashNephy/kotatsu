/**
 * @generated SignedSource<<712226f7f114631d12b5fc77af8f9789>>
 * @relayHash 5f3c11445f2c3b67234e9c1abbac74e4
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 3b05db2c3bd5fe4937edcdfbaaf3330dc2a2346c66bc9e76a58701e35d989400

import { ConcreteRequest } from 'relay-runtime';
export type WatchRuleListQuery$variables = Record<PropertyKey, never>;
export type WatchRuleListQuery$data = {
  readonly channelTypes: ReadonlyArray<{
    readonly displayName: string;
    readonly type: string;
  }>;
  readonly watchRules: ReadonlyArray<{
    readonly conditions: {
      readonly channelTypes: ReadonlyArray<string>;
      readonly keywords: ReadonlyArray<{
        readonly text: string;
      }>;
    };
    readonly enabled: boolean;
    readonly id: string;
    readonly name: string;
  }>;
};
export type WatchRuleListQuery = {
  response: WatchRuleListQuery$data;
  variables: WatchRuleListQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Literal",
        "name": "includeDisabled",
        "value": true
      }
    ],
    "concreteType": "ChannelType",
    "kind": "LinkedField",
    "name": "channelTypes",
    "plural": true,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "type",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "displayName",
        "storageKey": null
      }
    ],
    "storageKey": "channelTypes(includeDisabled:true)"
  },
  {
    "alias": null,
    "args": null,
    "concreteType": "WatchRule",
    "kind": "LinkedField",
    "name": "watchRules",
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
        "name": "enabled",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "concreteType": "ProgramConditions",
        "kind": "LinkedField",
        "name": "conditions",
        "plural": false,
        "selections": [
          {
            "alias": null,
            "args": null,
            "concreteType": "Keyword",
            "kind": "LinkedField",
            "name": "keywords",
            "plural": true,
            "selections": [
              {
                "alias": null,
                "args": null,
                "kind": "ScalarField",
                "name": "text",
                "storageKey": null
              }
            ],
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "channelTypes",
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
    "name": "WatchRuleListQuery",
    "selections": (v0/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "WatchRuleListQuery",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "cacheID": "5f3c11445f2c3b67234e9c1abbac74e4",
    "id": "3b05db2c3bd5fe4937edcdfbaaf3330dc2a2346c66bc9e76a58701e35d989400",
    "metadata": {},
    "name": "WatchRuleListQuery",
    "operationKind": "query",
    "text": "query WatchRuleListQuery {\n  channelTypes(includeDisabled: true) {\n    type\n    displayName\n  }\n  watchRules {\n    id\n    name\n    enabled\n    conditions {\n      keywords {\n        text\n      }\n      channelTypes\n    }\n  }\n}\n"
  }
};
})();

(node as any).hash = "0521bb3276f5ace39f00e56af584e700";

export default node;
