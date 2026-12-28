/**
 * @generated SignedSource<<800a4f7a29d9b68f174e1154069a0acd>>
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

import { ReaderFragment } from 'relay-runtime';
import { FragmentRefs } from "relay-runtime";
export type ServiceGuideRows_programs$data = ReadonlyArray<{
  readonly description: string;
  readonly endAt: string;
  readonly endUndecided: boolean;
  readonly genres: ReadonlyArray<{
    readonly lv1: number;
    readonly lv2: number;
  }>;
  readonly id: string;
  readonly name: string;
  readonly recorded: boolean;
  readonly startAt: string;
  readonly " $fragmentType": "ServiceGuideRows_programs";
}>;
export type ServiceGuideRows_programs$key = ReadonlyArray<{
  readonly " $data"?: ServiceGuideRows_programs$data;
  readonly " $fragmentSpreads": FragmentRefs<"ServiceGuideRows_programs">;
}>;

const node: ReaderFragment = {
  "argumentDefinitions": [],
  "kind": "Fragment",
  "metadata": {
    "plural": true
  },
  "name": "ServiceGuideRows_programs",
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
      "name": "name",
      "storageKey": null
    },
    {
      "alias": null,
      "args": null,
      "kind": "ScalarField",
      "name": "description",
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
      "name": "endAt",
      "storageKey": null
    },
    {
      "alias": null,
      "args": null,
      "kind": "ScalarField",
      "name": "endUndecided",
      "storageKey": null
    },
    {
      "alias": null,
      "args": null,
      "kind": "ScalarField",
      "name": "recorded",
      "storageKey": null
    },
    {
      "alias": null,
      "args": null,
      "concreteType": "Genre",
      "kind": "LinkedField",
      "name": "genres",
      "plural": true,
      "selections": [
        {
          "alias": null,
          "args": null,
          "kind": "ScalarField",
          "name": "lv1",
          "storageKey": null
        },
        {
          "alias": null,
          "args": null,
          "kind": "ScalarField",
          "name": "lv2",
          "storageKey": null
        }
      ],
      "storageKey": null
    }
  ],
  "type": "Program",
  "abstractKey": null
};

(node as any).hash = "e29a7120d945419556ed34304438a503";

export default node;
