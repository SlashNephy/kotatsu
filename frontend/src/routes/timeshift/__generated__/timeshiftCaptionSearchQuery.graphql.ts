/**
 * @generated SignedSource<<633fe96acfac4972094f0ec9235377aa>>
 * @relayHash 1f3b061f41fafbb5c6790e4ffc990109
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID fc9386663a79b1b42890c306cea7d9e6652e58c7f5ba856a1236bd4b9145d2f4

import { ConcreteRequest } from 'relay-runtime';
export type KeywordMatch = "ALL" | "ANY" | "%future added value";
export type CaptionKeywordInput = {
  caseSensitive?: boolean;
  regexp?: boolean;
  text: string;
};
export type timeshiftCaptionSearchQuery$variables = {
  keywordMatch: KeywordMatch;
  keywords: ReadonlyArray<CaptionKeywordInput>;
  serviceId?: string | null | undefined;
};
export type timeshiftCaptionSearchQuery$data = {
  readonly timeshiftCaptionSearch: {
    readonly results: ReadonlyArray<{
      readonly matches: ReadonlyArray<{
        readonly from: string;
        readonly text: string;
      }>;
      readonly program: {
        readonly endAt: string | null | undefined;
        readonly name: string;
        readonly service: {
          readonly id: string;
          readonly logoUrl: string | null | undefined;
          readonly name: string;
        };
        readonly startAt: string;
      };
    }>;
    readonly truncated: boolean;
  };
};
export type timeshiftCaptionSearchQuery = {
  response: timeshiftCaptionSearchQuery$data;
  variables: timeshiftCaptionSearchQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "keywordMatch"
},
v1 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "keywords"
},
v2 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "serviceId"
},
v3 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "name",
  "storageKey": null
},
v4 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "keywordMatch",
        "variableName": "keywordMatch"
      },
      {
        "kind": "Variable",
        "name": "keywords",
        "variableName": "keywords"
      },
      {
        "kind": "Variable",
        "name": "serviceId",
        "variableName": "serviceId"
      }
    ],
    "concreteType": "TimeshiftCaptionSearch",
    "kind": "LinkedField",
    "name": "timeshiftCaptionSearch",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "truncated",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "concreteType": "TimeshiftCaptionResult",
        "kind": "LinkedField",
        "name": "results",
        "plural": true,
        "selections": [
          {
            "alias": null,
            "args": null,
            "concreteType": "TimeshiftProgram",
            "kind": "LinkedField",
            "name": "program",
            "plural": false,
            "selections": [
              (v3/*:: as any*/),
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
                "concreteType": "Service",
                "kind": "LinkedField",
                "name": "service",
                "plural": false,
                "selections": [
                  {
                    "alias": null,
                    "args": null,
                    "kind": "ScalarField",
                    "name": "id",
                    "storageKey": null
                  },
                  (v3/*:: as any*/),
                  {
                    "alias": null,
                    "args": null,
                    "kind": "ScalarField",
                    "name": "logoUrl",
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
            "concreteType": "TimeshiftCaptionMatch",
            "kind": "LinkedField",
            "name": "matches",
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
                "name": "text",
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
    "name": "timeshiftCaptionSearchQuery",
    "selections": (v4/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [
      (v1/*:: as any*/),
      (v0/*:: as any*/),
      (v2/*:: as any*/)
    ],
    "kind": "Operation",
    "name": "timeshiftCaptionSearchQuery",
    "selections": (v4/*:: as any*/)
  },
  "params": {
    "id": "fc9386663a79b1b42890c306cea7d9e6652e58c7f5ba856a1236bd4b9145d2f4",
    "metadata": {},
    "name": "timeshiftCaptionSearchQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "9498e4921dde4e05a8d326bfe7e19043";

export default node;
