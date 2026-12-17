/**
 * @generated SignedSource<<fbb7ac360e93dd84e61ad16fb877353e>>
 * @relayHash 15c3b4c49d859939905983ed3e17a737
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID c53a8e77f666384e304332385e96930ba039665f031b207bc3f51642a8e1a188

import { ConcreteRequest } from 'relay-runtime';
export type PlayerCommandType = "OPEN" | "PAUSE" | "PLAY" | "PRESS_KEY" | "SEEK" | "SELECT_AUDIO" | "SET_MUTED" | "SET_VOLUME" | "STOP" | "%future added value";
export type useRemotePlayerCommandsSubscription$variables = {
  after?: string | null | undefined;
  id: string;
};
export type useRemotePlayerCommandsSubscription$data = {
  readonly playerCommands: {
    readonly audio: string | null | undefined;
    readonly id: string;
    readonly key: string | null | undefined;
    readonly muted: boolean | null | undefined;
    readonly position: number | null | undefined;
    readonly recordingId: string | null | undefined;
    readonly serviceId: string | null | undefined;
    readonly type: PlayerCommandType;
    readonly volume: number | null | undefined;
  };
};
export type useRemotePlayerCommandsSubscription = {
  response: useRemotePlayerCommandsSubscription$data;
  variables: useRemotePlayerCommandsSubscription$variables;
};

const node: ConcreteRequest = (function(){
var v0 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "after"
},
v1 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "id"
},
v2 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "after",
        "variableName": "after"
      },
      {
        "kind": "Variable",
        "name": "id",
        "variableName": "id"
      }
    ],
    "concreteType": "PlayerCommand",
    "kind": "LinkedField",
    "name": "playerCommands",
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
        "name": "type",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "position",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "volume",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "muted",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "audio",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "key",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "serviceId",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "recordingId",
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
    "name": "useRemotePlayerCommandsSubscription",
    "selections": (v2/*:: as any*/),
    "type": "Subscription",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [
      (v1/*:: as any*/),
      (v0/*:: as any*/)
    ],
    "kind": "Operation",
    "name": "useRemotePlayerCommandsSubscription",
    "selections": (v2/*:: as any*/)
  },
  "params": {
    "id": "c53a8e77f666384e304332385e96930ba039665f031b207bc3f51642a8e1a188",
    "metadata": {},
    "name": "useRemotePlayerCommandsSubscription",
    "operationKind": "subscription",
    "text": null
  }
};
})();

(node as any).hash = "848d4d4848cc918f1c3755ebd8d03e97";

export default node;
