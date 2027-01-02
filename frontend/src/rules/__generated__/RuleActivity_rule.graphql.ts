/**
 * @generated SignedSource<<2464795f6eca2249a3c79db2d95abe21>>
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

import { ReaderFragment } from 'relay-runtime';
export type RuleActivityState = "ENDED" | "STALLED" | "%future added value";
import { FragmentRefs } from "relay-runtime";
export type RuleActivity_rule$data = {
  readonly activity: {
    readonly lastRecorded: {
      readonly name: string;
      readonly recordingId: string | null | undefined;
      readonly startAt: string;
    };
    readonly missedCount: number;
    readonly state: RuleActivityState;
  } | null | undefined;
  readonly enabled: boolean;
  readonly " $fragmentType": "RuleActivity_rule";
};
export type RuleActivity_rule$key = {
  readonly " $data"?: RuleActivity_rule$data;
  readonly " $fragmentSpreads": FragmentRefs<"RuleActivity_rule">;
};

const node: ReaderFragment = {
  "argumentDefinitions": [],
  "kind": "Fragment",
  "metadata": null,
  "name": "RuleActivity_rule",
  "selections": [
    {
      "alias": null,
      "args": null,
      "kind": "ScalarField",
      "name": "enabled",
      "storageKey": null
    },
    {
      "alias": null,
      "args": null,
      "concreteType": "RuleActivity",
      "kind": "LinkedField",
      "name": "activity",
      "plural": false,
      "selections": [
        {
          "alias": null,
          "args": null,
          "kind": "ScalarField",
          "name": "state",
          "storageKey": null
        },
        {
          "alias": null,
          "args": null,
          "kind": "ScalarField",
          "name": "missedCount",
          "storageKey": null
        },
        {
          "alias": null,
          "args": null,
          "concreteType": "RuleLastRecorded",
          "kind": "LinkedField",
          "name": "lastRecorded",
          "plural": false,
          "selections": [
            {
              "alias": null,
              "args": null,
              "kind": "ScalarField",
              "name": "name",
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
              "kind": "ScalarField",
              "name": "recordingId",
              "storageKey": null
            }
          ],
          "storageKey": null
        }
      ],
      "storageKey": null
    }
  ],
  "type": "Rule",
  "abstractKey": null
};

(node as any).hash = "a313625b7d34a7472201f66e91acfeb5";

export default node;
