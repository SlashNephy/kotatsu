/**
 * @generated SignedSource<<94eb7e16c4c8871c0191f812947d091f>>
 * @relayHash a42b6cc1deec7f1af9695495fdba5e86
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID a14954e40d558f457f47975546a6b79e40febf77688733964d8310756dbabd61

import { ConcreteRequest } from 'relay-runtime';
export type guideReservationProgramQuery$variables = {
  id: string;
};
export type guideReservationProgramQuery$data = {
  readonly node: {
    readonly program?: {
      readonly id: string;
    } | null | undefined;
  } | null | undefined;
};
export type guideReservationProgramQuery = {
  response: guideReservationProgramQuery$data;
  variables: guideReservationProgramQuery$variables;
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
    "kind": "Variable",
    "name": "id",
    "variableName": "id"
  }
],
v2 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "id",
  "storageKey": null
},
v3 = {
  "kind": "InlineFragment",
  "selections": [
    {
      "alias": null,
      "args": null,
      "concreteType": "Program",
      "kind": "LinkedField",
      "name": "program",
      "plural": false,
      "selections": [
        (v2/*:: as any*/)
      ],
      "storageKey": null
    }
  ],
  "type": "Reservation",
  "abstractKey": null
};
return {
  "fragment": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "guideReservationProgramQuery",
    "selections": [
      {
        "alias": null,
        "args": (v1/*:: as any*/),
        "concreteType": null,
        "kind": "LinkedField",
        "name": "node",
        "plural": false,
        "selections": [
          (v3/*:: as any*/)
        ],
        "storageKey": null
      }
    ],
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "guideReservationProgramQuery",
    "selections": [
      {
        "alias": null,
        "args": (v1/*:: as any*/),
        "concreteType": null,
        "kind": "LinkedField",
        "name": "node",
        "plural": false,
        "selections": [
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "__typename",
            "storageKey": null
          },
          (v3/*:: as any*/),
          (v2/*:: as any*/)
        ],
        "storageKey": null
      }
    ]
  },
  "params": {
    "id": "a14954e40d558f457f47975546a6b79e40febf77688733964d8310756dbabd61",
    "metadata": {},
    "name": "guideReservationProgramQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "e1958dc8e65f40b25403b366ebc6d6bd";

export default node;
