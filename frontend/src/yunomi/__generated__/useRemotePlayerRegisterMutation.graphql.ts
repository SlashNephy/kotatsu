/**
 * @generated SignedSource<<b33d0e1408d1bfb614764a68e011c5f5>>
 * @relayHash 8e937e86900b0d4f0be42a6948acdd89
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 291e3295690e93d0c06cdf0e75933d1f23345cfe8444d0fade9fbdcb24081045

import { ConcreteRequest } from 'relay-runtime';
export type PlayerKind = "LIVE" | "RECORDING" | "%future added value";
export type PlayerStateInput = {
  audio?: string | null | undefined;
  audios: ReadonlyArray<PlayerAudioInput>;
  dataBroadcast: boolean;
  duration?: number | null | undefined;
  keyGroups: ReadonlyArray<string>;
  kind: PlayerKind;
  muted: boolean;
  paused: boolean;
  position?: number | null | undefined;
  target: string;
  title?: string | null | undefined;
  volume: number;
};
export type PlayerAudioInput = {
  id: string;
  label: string;
};
export type useRemotePlayerRegisterMutation$variables = {
  key: string;
  state: PlayerStateInput;
};
export type useRemotePlayerRegisterMutation$data = {
  readonly registerPlayer: {
    readonly id: string;
  };
};
export type useRemotePlayerRegisterMutation = {
  response: useRemotePlayerRegisterMutation$data;
  variables: useRemotePlayerRegisterMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "key"
},
v1 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "state"
},
v2 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "key",
        "variableName": "key"
      },
      {
        "kind": "Variable",
        "name": "state",
        "variableName": "state"
      }
    ],
    "concreteType": "Player",
    "kind": "LinkedField",
    "name": "registerPlayer",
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
    "argumentDefinitions": [
      (v0/*:: as any*/),
      (v1/*:: as any*/)
    ],
    "kind": "Fragment",
    "metadata": null,
    "name": "useRemotePlayerRegisterMutation",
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
    "name": "useRemotePlayerRegisterMutation",
    "selections": (v2/*:: as any*/)
  },
  "params": {
    "cacheID": "8e937e86900b0d4f0be42a6948acdd89",
    "id": "291e3295690e93d0c06cdf0e75933d1f23345cfe8444d0fade9fbdcb24081045",
    "metadata": {},
    "name": "useRemotePlayerRegisterMutation",
    "operationKind": "mutation",
    "text": "mutation useRemotePlayerRegisterMutation(\n  $state: PlayerStateInput!\n  $key: String!\n) {\n  registerPlayer(state: $state, key: $key) {\n    id\n  }\n}\n"
  }
};
})();

(node as any).hash = "7d2307189cfd758a558a245ea30c62c1";

export default node;
