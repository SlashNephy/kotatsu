/**
 * @generated SignedSource<<307627f05f487517de64ae56ed0ceed6>>
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

import { ReaderFragment } from 'relay-runtime';
export type ReservationKind = "PROGRAM" | "RULE" | "TIME" | "%future added value";
import { FragmentRefs } from "relay-runtime";
export type ReservationPeers_assignment$data = {
  readonly peers: ReadonlyArray<{
    readonly id: string;
    readonly kind: ReservationKind;
    readonly name: string;
    readonly service: {
      readonly channelType: {
        readonly type: string;
      };
      readonly name: string;
    };
    readonly startAt: string;
  }>;
  readonly " $fragmentType": "ReservationPeers_assignment";
};
export type ReservationPeers_assignment$key = {
  readonly " $data"?: ReservationPeers_assignment$data;
  readonly " $fragmentSpreads": FragmentRefs<"ReservationPeers_assignment">;
};

const node: ReaderFragment = (function(){
var v0 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "name",
  "storageKey": null
};
return {
  "argumentDefinitions": [],
  "kind": "Fragment",
  "metadata": null,
  "name": "ReservationPeers_assignment",
  "selections": [
    {
      "alias": null,
      "args": null,
      "concreteType": "Reservation",
      "kind": "LinkedField",
      "name": "peers",
      "plural": true,
      "selections": [
        {
          "alias": null,
          "args": null,
          "kind": "ScalarField",
          "name": "id",
          "storageKey": null
        },
        (v0/*:: as any*/),
        {
          "alias": null,
          "args": null,
          "kind": "ScalarField",
          "name": "kind",
          "storageKey": null
        },
        {
          "alias": null,
          "args": null,
          "kind": "ScalarField",
          "name": "startAt",
          "storageKey": null
        },
        {
          "alias": null,
          "args": null,
          "concreteType": "Service",
          "kind": "LinkedField",
          "name": "service",
          "plural": false,
          "selections": [
            (v0/*:: as any*/),
            {
              "alias": null,
              "args": null,
              "concreteType": "ChannelType",
              "kind": "LinkedField",
              "name": "channelType",
              "plural": false,
              "selections": [
                {
                  "alias": null,
                  "args": null,
                  "kind": "ScalarField",
                  "name": "type",
                  "storageKey": null
                }
              ],
              "storageKey": null
            }
          ],
          "storageKey": null
        }
      ],
      "storageKey": null
    }
  ],
  "type": "ReservationAssignment",
  "abstractKey": null
};
})();

(node as any).hash = "0c898e1154f2eb642f3edc390a48ad33";

export default node;
