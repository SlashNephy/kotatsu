/**
 * @generated SignedSource<<691c29fb01d2c3a70b1aefa1c8435e53>>
 * @relayHash a351510a386b1697a33fcf46be65e2b7
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID a68c0bb1815f3b0cc6f1b549b98d0295857d7986c7d35e74076dd427b01e5775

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
      readonly gone: boolean;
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
          (v1/*:: as any*/),
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "gone",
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
    "id": "a68c0bb1815f3b0cc6f1b549b98d0295857d7986c7d35e74076dd427b01e5775",
    "metadata": {},
    "name": "KeywordDialogUpdateMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "babc1a1421e5af404a95059aa75b8f3c";

export default node;
