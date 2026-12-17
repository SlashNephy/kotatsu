/**
 * @generated SignedSource<<ee87241bcd558a18de22ed3fdd01674a>>
 * @relayHash 3dddafe3255381789b9c4bab77c55e98
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID a19a8d02e534a15760b5935e2e4bbeda8112afbdc189c4b3f5a6c84b03614545

import { ConcreteRequest } from 'relay-runtime';
export type LiveStreamSessionInput = {
  audio: number;
  preset: string;
};
export type useBroadcastClockSubscription$variables = {
  service: string;
  session?: LiveStreamSessionInput | null | undefined;
};
export type useBroadcastClockSubscription$data = {
  readonly liveStreamRates: {
    readonly broadcastClock: {
      readonly pcr: number;
      readonly receivedAt: string;
    } | null | undefined;
    readonly serverTime: string;
  };
};
export type useBroadcastClockSubscription = {
  response: useBroadcastClockSubscription$data;
  variables: useBroadcastClockSubscription$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "service"
  },
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "session"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "service",
        "variableName": "service"
      },
      {
        "kind": "Variable",
        "name": "session",
        "variableName": "session"
      }
    ],
    "concreteType": "LiveStreamRates",
    "kind": "LinkedField",
    "name": "liveStreamRates",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "concreteType": "BroadcastClock",
        "kind": "LinkedField",
        "name": "broadcastClock",
        "plural": false,
        "selections": [
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "pcr",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "receivedAt",
            "storageKey": null
          }
        ],
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "serverTime",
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
    "name": "useBroadcastClockSubscription",
    "selections": (v1/*:: as any*/),
    "type": "Subscription",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "useBroadcastClockSubscription",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "cacheID": "3dddafe3255381789b9c4bab77c55e98",
    "id": "a19a8d02e534a15760b5935e2e4bbeda8112afbdc189c4b3f5a6c84b03614545",
    "metadata": {},
    "name": "useBroadcastClockSubscription",
    "operationKind": "subscription",
    "text": "subscription useBroadcastClockSubscription(\n  $service: ID!\n  $session: LiveStreamSessionInput\n) {\n  liveStreamRates(service: $service, session: $session) {\n    broadcastClock {\n      pcr\n      receivedAt\n    }\n    serverTime\n  }\n}\n"
  }
};
})();

(node as any).hash = "065ee5cf284fe339d86e9c6fe5ced5ad";

export default node;
