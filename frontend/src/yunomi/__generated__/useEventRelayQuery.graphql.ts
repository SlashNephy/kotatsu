/**
 * @generated SignedSource<<deeefdfae3a36675b0fb08d8db45f80d>>
 * @relayHash 091880dfd9be8033e737662c5b7c76a7
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID bf88832e13e3097d1d2e48b904bd2fa5cd6fc9b7ec423842d73ef5b44b4d05c9

import { ConcreteRequest } from 'relay-runtime';
export type useEventRelayQuery$variables = {
  from: string;
  id: string;
  to: string;
};
export type useEventRelayQuery$data = {
  readonly guide: ReadonlyArray<{
    readonly programs: ReadonlyArray<{
      readonly endAt: string;
      readonly endUndecided: boolean;
      readonly id: string;
      readonly relayedTo: ReadonlyArray<{
        readonly program: {
          readonly id: string;
          readonly startAt: string;
        } | null | undefined;
        readonly service: {
          readonly id: string;
          readonly name: string;
        };
      }>;
      readonly startAt: string;
    }>;
  }>;
};
export type useEventRelayQuery = {
  response: useEventRelayQuery$data;
  variables: useEventRelayQuery$variables;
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
  "name": "id"
},
v2 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "to"
},
v3 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "id",
  "storageKey": null
},
v4 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "startAt",
  "storageKey": null
},
v5 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "from",
        "variableName": "from"
      },
      {
        "items": [
          {
            "kind": "Variable",
            "name": "services.0",
            "variableName": "id"
          }
        ],
        "kind": "ListValue",
        "name": "services"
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
          (v3/*:: as any*/),
          (v4/*:: as any*/),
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
            "concreteType": "ProgramRelay",
            "kind": "LinkedField",
            "name": "relayedTo",
            "plural": true,
            "selections": [
              {
                "alias": null,
                "args": null,
                "concreteType": "Service",
                "kind": "LinkedField",
                "name": "service",
                "plural": false,
                "selections": [
                  (v3/*:: as any*/),
                  {
                    "alias": null,
                    "args": null,
                    "kind": "ScalarField",
                    "name": "name",
                    "storageKey": null
                  }
                ],
                "storageKey": null
              },
              {
                "alias": null,
                "args": null,
                "concreteType": "Program",
                "kind": "LinkedField",
                "name": "program",
                "plural": false,
                "selections": [
                  (v3/*:: as any*/),
                  (v4/*:: as any*/)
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
    "argumentDefinitions": [
      (v0/*:: as any*/),
      (v1/*:: as any*/),
      (v2/*:: as any*/)
    ],
    "kind": "Fragment",
    "metadata": null,
    "name": "useEventRelayQuery",
    "selections": (v5/*:: as any*/),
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
    "name": "useEventRelayQuery",
    "selections": (v5/*:: as any*/)
  },
  "params": {
    "id": "bf88832e13e3097d1d2e48b904bd2fa5cd6fc9b7ec423842d73ef5b44b4d05c9",
    "metadata": {},
    "name": "useEventRelayQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "6e2b1a54fed27a0cd09655af9e9ab012";

export default node;
