/**
 * @generated SignedSource<<8ffbfdfa41185fdc9cb11a53b821c02c>>
 * @relayHash 6b693e797c00001f148e4c61e8d56b22
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID e61f06a5533da4af582aae137c2d6adca2c89e933e1b4439e5353d20051adb9f

import { ConcreteRequest } from 'relay-runtime';
export type PlaybackIntervalInput = {
  from: string;
  to: string;
};
export type usePlaybackReporterMutation$variables = {
  anime: boolean;
  drama: boolean;
  intervals: ReadonlyArray<PlaybackIntervalInput>;
  libraryFileId?: string | null | undefined;
  recordingId?: string | null | undefined;
  serviceId?: string | null | undefined;
};
export type usePlaybackReporterMutation$data = {
  readonly reportAnimePlayback: boolean;
};
export type usePlaybackReporterMutation = {
  response: usePlaybackReporterMutation$data;
  variables: usePlaybackReporterMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "anime"
},
v1 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "drama"
},
v2 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "intervals"
},
v3 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "libraryFileId"
},
v4 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "recordingId"
},
v5 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "serviceId"
},
v6 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "anime",
        "variableName": "anime"
      },
      {
        "kind": "Variable",
        "name": "drama",
        "variableName": "drama"
      },
      {
        "kind": "Variable",
        "name": "intervals",
        "variableName": "intervals"
      },
      {
        "kind": "Variable",
        "name": "libraryFileId",
        "variableName": "libraryFileId"
      },
      {
        "kind": "Variable",
        "name": "recordingId",
        "variableName": "recordingId"
      },
      {
        "kind": "Variable",
        "name": "serviceId",
        "variableName": "serviceId"
      }
    ],
    "kind": "ScalarField",
    "name": "reportAnimePlayback",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": [
      (v0/*:: as any*/),
      (v1/*:: as any*/),
      (v2/*:: as any*/),
      (v3/*:: as any*/),
      (v4/*:: as any*/),
      (v5/*:: as any*/)
    ],
    "kind": "Fragment",
    "metadata": null,
    "name": "usePlaybackReporterMutation",
    "selections": (v6/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [
      (v5/*:: as any*/),
      (v4/*:: as any*/),
      (v3/*:: as any*/),
      (v2/*:: as any*/),
      (v0/*:: as any*/),
      (v1/*:: as any*/)
    ],
    "kind": "Operation",
    "name": "usePlaybackReporterMutation",
    "selections": (v6/*:: as any*/)
  },
  "params": {
    "id": "e61f06a5533da4af582aae137c2d6adca2c89e933e1b4439e5353d20051adb9f",
    "metadata": {},
    "name": "usePlaybackReporterMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "b584d899bf17d640d92c742950282235";

export default node;
