/**
 * @generated SignedSource<<531a829428c4e831a4f2070a7adc7ec7>>
 * @relayHash 3021fd0df3edb7c762607b12b32a8838
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 7cda08c10480aae7e5eedd6d9f2223070b2791df87edeaa3443356162932f7b1

import { ConcreteRequest } from 'relay-runtime';
export type PinButtonMutation$variables = {
  id: string;
  pinned: boolean;
};
export type PinButtonMutation$data = {
  readonly setServicePinned: ReadonlyArray<{
    readonly id: string;
  }>;
};
export type PinButtonMutation = {
  response: PinButtonMutation$data;
  variables: PinButtonMutation$variables;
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
    "name": "pinned"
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
        "kind": "Variable",
        "name": "pinned",
        "variableName": "pinned"
      }
    ],
    "concreteType": "Service",
    "kind": "LinkedField",
    "name": "setServicePinned",
    "plural": true,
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
    "name": "PinButtonMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "PinButtonMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "7cda08c10480aae7e5eedd6d9f2223070b2791df87edeaa3443356162932f7b1",
    "metadata": {},
    "name": "PinButtonMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "e61566b373ba5be9c1f55faf03d0d469";

export default node;
