/**
 * @generated SignedSource<<3f8305909051d689906c923edaf7d5bd>>
 * @relayHash f6c3e51467547774c03e477fab265d2b
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 80a71b07b82e69489532d265515eb93ae021d9c1f06e49586fd87cba5efcca33

import { ConcreteRequest } from 'relay-runtime';
export type DeletionCandidatesProtectMutation$variables = {
  id: string;
};
export type DeletionCandidatesProtectMutation$data = {
  readonly setRecordingProtected: {
    readonly id: string;
    readonly protected: boolean;
  };
};
export type DeletionCandidatesProtectMutation = {
  response: DeletionCandidatesProtectMutation$data;
  variables: DeletionCandidatesProtectMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "id"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "id",
        "variableName": "id"
      },
      {
        "kind": "Literal",
        "name": "protected",
        "value": true
      }
    ],
    "concreteType": "Recording",
    "kind": "LinkedField",
    "name": "setRecordingProtected",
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
        "name": "protected",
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
    "name": "DeletionCandidatesProtectMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "DeletionCandidatesProtectMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "80a71b07b82e69489532d265515eb93ae021d9c1f06e49586fd87cba5efcca33",
    "metadata": {},
    "name": "DeletionCandidatesProtectMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "29544c6037f39d829d6c530b3a6dba62";

export default node;
