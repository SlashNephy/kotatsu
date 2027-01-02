/**
 * @generated SignedSource<<7fdb222c4ffd7edfdd6385acc305a7d0>>
 * @relayHash fb5dc6fa1f0101e12e15e9ad2b033b86
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 8c09f1d236e0aab408db45daf88227b4078c78d3036535138b6c89f6a1af5768

import { ConcreteRequest } from 'relay-runtime';
export type CaptionKeywordSettingsInput = {
  caseSensitive?: boolean;
  regexp?: boolean;
  serviceIds?: ReadonlyArray<string>;
  text: string;
};
export type KeywordDialogCreateMutation$variables = {
  input: CaptionKeywordSettingsInput;
};
export type KeywordDialogCreateMutation$data = {
  readonly createCaptionKeyword: {
    readonly id: string;
  };
};
export type KeywordDialogCreateMutation = {
  response: KeywordDialogCreateMutation$data;
  variables: KeywordDialogCreateMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "input"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "input",
        "variableName": "input"
      }
    ],
    "concreteType": "CaptionKeyword",
    "kind": "LinkedField",
    "name": "createCaptionKeyword",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "id",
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
    "name": "KeywordDialogCreateMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "KeywordDialogCreateMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "8c09f1d236e0aab408db45daf88227b4078c78d3036535138b6c89f6a1af5768",
    "metadata": {},
    "name": "KeywordDialogCreateMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "c4cb7ac1b1fbd05e349c61302391e087";

export default node;
