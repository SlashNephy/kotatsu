/**
 * @generated SignedSource<<737d779aaea6af2dad74d43b8d0006b2>>
 * @relayHash 9acc002ecc57ceee141cada6b5f695f9
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID dc9f8c918ed69f63743f19e826d022b4dce159b8276702dc930df72486af9826

import { ConcreteRequest } from 'relay-runtime';
export type useWatchPositionSaverMutation$variables = {
  id: string;
  positionMs: number;
};
export type useWatchPositionSaverMutation$data = {
  readonly saveWatchPosition: {
    readonly id: string;
    readonly watchPositionMs: number | null | undefined;
    readonly watched: boolean;
  };
};
export type useWatchPositionSaverMutation = {
  response: useWatchPositionSaverMutation$data;
  variables: useWatchPositionSaverMutation$variables;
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
    "name": "positionMs"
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
        "name": "positionMs",
        "variableName": "positionMs"
      }
    ],
    "concreteType": "Recording",
    "kind": "LinkedField",
    "name": "saveWatchPosition",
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
        "name": "watchPositionMs",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "watched",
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
    "name": "useWatchPositionSaverMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "useWatchPositionSaverMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "cacheID": "9acc002ecc57ceee141cada6b5f695f9",
    "id": "dc9f8c918ed69f63743f19e826d022b4dce159b8276702dc930df72486af9826",
    "metadata": {},
    "name": "useWatchPositionSaverMutation",
    "operationKind": "mutation",
    "text": "mutation useWatchPositionSaverMutation(\n  $id: ID!\n  $positionMs: Int64!\n) {\n  saveWatchPosition(id: $id, positionMs: $positionMs) {\n    id\n    watchPositionMs\n    watched\n  }\n}\n"
  }
};
})();

(node as any).hash = "d9487f4e97d0ed79717b11004e2764fa";

export default node;
