/**
 * @generated SignedSource<<3dfe92dd31a50c2ef1f6499a06847512>>
 * @relayHash 81754f52f6fe5f8af2ef5cb5fd67044c
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 541a824d1053326664870d5be59d44b18b8d0365047209d5380877037608f8d9

import { ConcreteRequest } from 'relay-runtime';
export type CaptionKeywordSettingsInput = {
  caseSensitive?: boolean;
  regexp?: boolean;
  serviceIds?: ReadonlyArray<string>;
  text: string;
};
export type KeywordDialogUpdateMutation$variables = {
  id: string;
  input: CaptionKeywordSettingsInput;
};
export type KeywordDialogUpdateMutation$data = {
  readonly updateCaptionKeyword: {
    readonly caseSensitive: boolean;
    readonly id: string;
    readonly regexp: boolean;
    readonly services: ReadonlyArray<{
      readonly id: string;
    }>;
    readonly text: string;
  };
};
export type KeywordDialogUpdateMutation = {
  response: KeywordDialogUpdateMutation$data;
  variables: KeywordDialogUpdateMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "id"
  },
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "input"
  }
],
v1 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "id",
  "storageKey": null
},
v2 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "id",
        "variableName": "id"
      },
      {
        "kind": "Variable",
        "name": "input",
        "variableName": "input"
      }
    ],
    "concreteType": "CaptionKeyword",
    "kind": "LinkedField",
    "name": "updateCaptionKeyword",
    "plural": false,
    "selections": [
      (v1/*:: as any*/),
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "text",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "regexp",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "caseSensitive",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "concreteType": "Service",
        "kind": "LinkedField",
        "name": "services",
        "plural": true,
        "selections": [
          (v1/*:: as any*/)
        ],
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
    "name": "KeywordDialogUpdateMutation",
    "selections": (v2/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "KeywordDialogUpdateMutation",
    "selections": (v2/*:: as any*/)
  },
  "params": {
    "id": "541a824d1053326664870d5be59d44b18b8d0365047209d5380877037608f8d9",
    "metadata": {},
    "name": "KeywordDialogUpdateMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "bdbde4e68cf36dec0d94dd2e409a01cc";

export default node;
