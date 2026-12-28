/**
 * @generated SignedSource<<a9361517ab3ae00936484385735a89d7>>
 * @relayHash a7ec0be462231227b55a669f28410492
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 7f8ec5e1747501ef04c1e6ba0ee869fda2f5dfb99be47749064742738ca495a8

import { ConcreteRequest } from 'relay-runtime';
export type ChannelTypeInput = {
  displayName?: string | null | undefined;
  enabled?: boolean | null | undefined;
  sortOrder?: number | null | undefined;
};
export type servicesChannelTypeMutation$variables = {
  input: ChannelTypeInput;
  type: string;
};
export type servicesChannelTypeMutation$data = {
  readonly updateChannelType: {
    readonly displayName: string;
    readonly enabled: boolean;
    readonly sortOrder: number;
    readonly type: string;
  };
};
export type servicesChannelTypeMutation = {
  response: servicesChannelTypeMutation$data;
  variables: servicesChannelTypeMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "input"
},
v1 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "type"
},
v2 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "input",
        "variableName": "input"
      },
      {
        "kind": "Variable",
        "name": "type",
        "variableName": "type"
      }
    ],
    "concreteType": "ChannelType",
    "kind": "LinkedField",
    "name": "updateChannelType",
    "plural": false,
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
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "sortOrder",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "enabled",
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
      (v1/*:: as any*/)
    ],
    "kind": "Fragment",
    "metadata": null,
    "name": "servicesChannelTypeMutation",
    "selections": (v2/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [
      (v1/*:: as any*/),
      (v0/*:: as any*/)
    ],
    "kind": "Operation",
    "name": "servicesChannelTypeMutation",
    "selections": (v2/*:: as any*/)
  },
  "params": {
    "id": "7f8ec5e1747501ef04c1e6ba0ee869fda2f5dfb99be47749064742738ca495a8",
    "metadata": {},
    "name": "servicesChannelTypeMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "6d717bdad6cd19a382818bca169c5229";

export default node;
