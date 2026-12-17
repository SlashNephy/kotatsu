/**
 * @generated SignedSource<<ae229f020ca14fe3a068be803e5728ca>>
 * @relayHash 8c7afb2197b60346efc4a6ef22e577e6
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 590596eda5f1c74f2213b1c8282307870def9354e0c91dea07560177356c6d72

import { ConcreteRequest } from 'relay-runtime';
export type DramaTitleOverrideInput = {
  exclude?: boolean;
  programName?: string | null | undefined;
  reset?: boolean;
  titleKey?: string | null | undefined;
  tmdbSeriesId?: number | null | undefined;
};
export type integrationsDramaOverrideMutation$variables = {
  input: DramaTitleOverrideInput;
};
export type integrationsDramaOverrideMutation$data = {
  readonly updateDramaTitleOverride: ReadonlyArray<{
    readonly titleKey: string;
  }>;
};
export type integrationsDramaOverrideMutation = {
  response: integrationsDramaOverrideMutation$data;
  variables: integrationsDramaOverrideMutation$variables;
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
    "concreteType": "DramaTitleOverride",
    "kind": "LinkedField",
    "name": "updateDramaTitleOverride",
    "plural": true,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "titleKey",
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
    "name": "integrationsDramaOverrideMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "integrationsDramaOverrideMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "590596eda5f1c74f2213b1c8282307870def9354e0c91dea07560177356c6d72",
    "metadata": {},
    "name": "integrationsDramaOverrideMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "1ba8495f17dd3300d3cab689968726f3";

export default node;
