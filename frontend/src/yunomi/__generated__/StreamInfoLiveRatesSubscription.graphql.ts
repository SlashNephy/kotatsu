/**
 * @generated SignedSource<<b51450282b4e517a8ac780aac3e9a532>>
 * @relayHash bae0b5543a2fbc815b52fb20c77022b3
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID f011ea689cd35bd1e6d8e014b34aac733b29db97888e439d24deb97927688355

import { ConcreteRequest } from 'relay-runtime';
export type LiveStreamSessionInput = {
  audio: number;
  preset: string;
};
export type StreamInfoLiveRatesSubscription$variables = {
  service: string;
  session?: LiveStreamSessionInput | null | undefined;
};
export type StreamInfoLiveRatesSubscription$data = {
  readonly liveStreamRates: {
    readonly audioBps: number;
    readonly broadcastClock: {
      readonly pcr: number;
      readonly receivedAt: string;
    } | null | undefined;
    readonly drops: number;
    readonly errors: number;
    readonly otherBps: number;
    readonly psiBps: number;
    readonly scrambled: number;
    readonly serverTime: string;
    readonly totalBps: number;
    readonly unknownBps: number;
    readonly videoBps: number;
  };
};
export type StreamInfoLiveRatesSubscription = {
  response: StreamInfoLiveRatesSubscription$data;
  variables: StreamInfoLiveRatesSubscription$variables;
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
        "kind": "ScalarField",
        "name": "videoBps",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "audioBps",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "otherBps",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "psiBps",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "unknownBps",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "totalBps",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "drops",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "errors",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "scrambled",
        "storageKey": null
      },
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
    "name": "StreamInfoLiveRatesSubscription",
    "selections": (v1/*:: as any*/),
    "type": "Subscription",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "StreamInfoLiveRatesSubscription",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "cacheID": "bae0b5543a2fbc815b52fb20c77022b3",
    "id": "f011ea689cd35bd1e6d8e014b34aac733b29db97888e439d24deb97927688355",
    "metadata": {},
    "name": "StreamInfoLiveRatesSubscription",
    "operationKind": "subscription",
    "text": "subscription StreamInfoLiveRatesSubscription(\n  $service: ID!\n  $session: LiveStreamSessionInput\n) {\n  liveStreamRates(service: $service, session: $session) {\n    videoBps\n    audioBps\n    otherBps\n    psiBps\n    unknownBps\n    totalBps\n    drops\n    errors\n    scrambled\n    broadcastClock {\n      pcr\n      receivedAt\n    }\n    serverTime\n  }\n}\n"
  }
};
})();

(node as any).hash = "dc2183025b4f42600e2eb337b028f19f";

export default node;
