/**
 * @generated SignedSource<<8e5c07e8bec2cd75b0e2d7a0aaff631b>>
 * @relayHash d835178cc40ca99f31ba5fea8a2eef4b
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 4367987b8f7a3ec75efa23eadaca9d5a9c809f185d90609026d9c0bab9bf59f4

import { ConcreteRequest } from 'relay-runtime';
export type RuleGroupHeaderReorderMutation$variables = {
  ids: ReadonlyArray<string>;
};
export type RuleGroupHeaderReorderMutation$data = {
  readonly reorderRuleGroups: ReadonlyArray<{
    readonly id: string;
    readonly name: string;
    readonly position: number;
  }>;
};
export type RuleGroupHeaderReorderMutation = {
  response: RuleGroupHeaderReorderMutation$data;
  variables: RuleGroupHeaderReorderMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "ids"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "ids",
        "variableName": "ids"
      }
    ],
    "concreteType": "RuleGroup",
    "kind": "LinkedField",
    "name": "reorderRuleGroups",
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
        "name": "position",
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
    "name": "RuleGroupHeaderReorderMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "RuleGroupHeaderReorderMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "4367987b8f7a3ec75efa23eadaca9d5a9c809f185d90609026d9c0bab9bf59f4",
    "metadata": {},
    "name": "RuleGroupHeaderReorderMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "7fc36538e817be7a885c614afd881e6d";

export default node;
