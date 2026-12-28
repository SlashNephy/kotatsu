/**
 * @generated SignedSource<<7ac4af29866ac5172147bd2fa92e47ea>>
 * @relayHash c6024ca8eeb64e99bb7182d860cb69bc
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 3e407fff04ba5f0995ca7774bf497f6833a877f2dde3f0b36a4ae47f738fa392

import { ConcreteRequest } from 'relay-runtime';
export type AnimeRecordSettingsInput = {
  notifyWishlist?: boolean | null | undefined;
  thresholdPercent: number;
  watchedOnLast: boolean;
  watchingOnEpisode: boolean;
  watchingOnFirst: boolean;
};
export type accountSettingsMutation$variables = {
  input: AnimeRecordSettingsInput;
};
export type accountSettingsMutation$data = {
  readonly updateAnimeRecordSettings: {
    readonly thresholdPercent: number;
  };
};
export type accountSettingsMutation = {
  response: accountSettingsMutation$data;
  variables: accountSettingsMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "input"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "input",
        "variableName": "input"
      }
    ],
    "concreteType": "AnimeRecordSettings",
    "kind": "LinkedField",
    "name": "updateAnimeRecordSettings",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "thresholdPercent",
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
    "name": "accountSettingsMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "accountSettingsMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "3e407fff04ba5f0995ca7774bf497f6833a877f2dde3f0b36a4ae47f738fa392",
    "metadata": {},
    "name": "accountSettingsMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "8c748c96b62995c0b1bf44b22c4789cc";

export default node;
