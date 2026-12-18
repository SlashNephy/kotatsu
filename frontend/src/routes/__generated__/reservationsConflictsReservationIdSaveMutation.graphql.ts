/**
 * @generated SignedSource<<652280809d8f0b139d97a04eebb776fd>>
 * @relayHash 7a34efc1902b313bb8fbef4bbacc7822
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 6452306c0f61a94da218ba60b0c25fb22c76330a13a0875d126b49b09ad27d84

import { ConcreteRequest } from 'relay-runtime';
export type CMDetector = "FFMPEG" | "LOGO" | "%future added value";
export type RecordingSettingsOverridesInput = {
  cmDetector?: CMDetector | null | undefined;
  detectCm?: boolean | null | undefined;
  endMarginSeconds?: number | null | undefined;
  fileNameTemplate?: string | null | undefined;
  generateCaptions?: boolean | null | undefined;
  joinSegments?: boolean | null | undefined;
  poolId?: string | null | undefined;
  priority?: number | null | undefined;
  startMarginSeconds?: number | null | undefined;
  transcodeFrameRate?: string | null | undefined;
  transcodePreset?: string | null | undefined;
};
export type reservationsConflictsReservationIdSaveMutation$variables = {
  id: string;
  settings: RecordingSettingsOverridesInput;
};
export type reservationsConflictsReservationIdSaveMutation$data = {
  readonly updateReservation: {
    readonly id: string;
    readonly settings: {
      readonly priority: number | null | undefined;
    };
  };
};
export type reservationsConflictsReservationIdSaveMutation = {
  response: reservationsConflictsReservationIdSaveMutation$data;
  variables: reservationsConflictsReservationIdSaveMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "id"
  },
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "settings"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "id",
        "variableName": "id"
      },
      {
        "fields": [
          {
            "kind": "Variable",
            "name": "settings",
            "variableName": "settings"
          }
        ],
        "kind": "ObjectValue",
        "name": "input"
      }
    ],
    "concreteType": "Reservation",
    "kind": "LinkedField",
    "name": "updateReservation",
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
        "concreteType": "RecordingSettingsOverrides",
        "kind": "LinkedField",
        "name": "settings",
        "plural": false,
        "selections": [
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "priority",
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
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "reservationsConflictsReservationIdSaveMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "reservationsConflictsReservationIdSaveMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "6452306c0f61a94da218ba60b0c25fb22c76330a13a0875d126b49b09ad27d84",
    "metadata": {},
    "name": "reservationsConflictsReservationIdSaveMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "7cd457690bc03fa51494a62c18779dc0";

export default node;
