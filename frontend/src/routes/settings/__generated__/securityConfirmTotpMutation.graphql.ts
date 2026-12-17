/**
 * @generated SignedSource<<1ae359d21ee786911dbc1687bb550b62>>
 * @relayHash 801d0c4f46902ce851603b11f79c63df
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID c664f91dbd63ce36dfcb417e9c8955b0b3221807f6e9bc78a2c1c4e44703498a

import { ConcreteRequest } from 'relay-runtime';
export type securityConfirmTotpMutation$variables = {
  code: string;
};
export type securityConfirmTotpMutation$data = {
  readonly confirmTotpEnrollment: {
    readonly codes: ReadonlyArray<string>;
  };
};
export type securityConfirmTotpMutation = {
  response: securityConfirmTotpMutation$data;
  variables: securityConfirmTotpMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "code"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "code",
        "variableName": "code"
      }
    ],
    "concreteType": "RecoveryCodes",
    "kind": "LinkedField",
    "name": "confirmTotpEnrollment",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "codes",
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
    "name": "securityConfirmTotpMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "securityConfirmTotpMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "cacheID": "801d0c4f46902ce851603b11f79c63df",
    "id": "c664f91dbd63ce36dfcb417e9c8955b0b3221807f6e9bc78a2c1c4e44703498a",
    "metadata": {},
    "name": "securityConfirmTotpMutation",
    "operationKind": "mutation",
    "text": "mutation securityConfirmTotpMutation(\n  $code: String!\n) {\n  confirmTotpEnrollment(code: $code) {\n    codes\n  }\n}\n"
  }
};
})();

(node as any).hash = "0b81c15db916d07ba9a2ef6476635a04";

export default node;
