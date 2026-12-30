/**
 * @generated SignedSource<<07953589fcbc194eaacf7868a9bc6025>>
 * @relayHash 6c398e556a9e331168d3b3dc34fd3d73
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 3e4537052a421d8f6366c9f2e6db86ffea5fe57de6143adac9477d8691d02670

import { ConcreteRequest } from 'relay-runtime';
export type DataChannel = "ADMIN" | "ANIME_FOLLOWING" | "ANIME_WISHLIST" | "ASSIGNMENTS" | "DRAMA_WATCHLIST" | "EPG" | "RECORDINGS" | "RESERVATIONS" | "RESERVATION_CONFLICTS" | "RULES" | "TUNERS" | "%future added value";
export type DataChangesSubscription$variables = Record<PropertyKey, never>;
export type DataChangesSubscription$data = {
  readonly viewerEvents: {
    readonly dataChange: {
      readonly channel: DataChannel;
      readonly version: number;
    } | null | undefined;
    readonly liveStreamScrambled: {
      readonly decidedAt: string;
      readonly service: string;
    } | null | undefined;
    readonly streamsDraining: boolean | null | undefined;
    readonly unreadNotificationCount: number | null | undefined;
    readonly viewerId: string | null | undefined;
    readonly viewerSettingsVersion: number | null | undefined;
  };
};
export type DataChangesSubscription = {
  response: DataChangesSubscription$data;
  variables: DataChangesSubscription$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": null,
    "concreteType": "ViewerEvent",
    "kind": "LinkedField",
    "name": "viewerEvents",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "viewerId",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "concreteType": "DataChange",
        "kind": "LinkedField",
        "name": "dataChange",
        "plural": false,
        "selections": [
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "channel",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "version",
            "storageKey": null
          }
        ],
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "viewerSettingsVersion",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "unreadNotificationCount",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "streamsDraining",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "concreteType": "LiveStreamScrambled",
        "kind": "LinkedField",
        "name": "liveStreamScrambled",
        "plural": false,
        "selections": [
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "service",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "decidedAt",
            "storageKey": null
          }
        ],
        "storageKey": null
      }
    ],
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": [],
    "kind": "Fragment",
    "metadata": null,
    "name": "DataChangesSubscription",
    "selections": (v0/*:: as any*/),
    "type": "Subscription",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "DataChangesSubscription",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "id": "3e4537052a421d8f6366c9f2e6db86ffea5fe57de6143adac9477d8691d02670",
    "metadata": {},
    "name": "DataChangesSubscription",
    "operationKind": "subscription",
    "text": null
  }
};
})();

(node as any).hash = "4ff515109f665c349241912abb598893";

export default node;
