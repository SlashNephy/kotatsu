/**
 * @generated SignedSource<<8d8034b11c2397988f07f1d075cf96ae>>
 * @relayHash 9f46f429809f3e0b1084081eda056322
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 6c3e1ac4998b6d9eb8ec471fd31f6dc47c36f1920b8f1aa7fec4454c9fb0c4a7

import { ConcreteRequest } from 'relay-runtime';
import { Result } from "relay-runtime";
export type AssignmentState = "CONFLICT" | "OK" | "PARTIAL" | "PENDING" | "%future added value";
export type CMDetector = "FFMPEG" | "LOGO" | "%future added value";
export type Role = "ADMIN" | "MEMBER" | "VIEWER" | "%future added value";
export type ReservationConflictChange = {
  enabled?: boolean | null | undefined;
  priority?: number | null | undefined;
  reservation: string;
};
export type reservationsConflictsReservationIdQuery$variables = {
  changes: ReadonlyArray<ReservationConflictChange>;
  id: string;
};
export type reservationsConflictsReservationIdQuery$data = {
  readonly reservationConflict: Result<{
    readonly entries: ReadonlyArray<{
      readonly fullEndAt: string;
      readonly fullStartAt: string;
      readonly priority: number;
      readonly recording: boolean;
      readonly reservation: {
        readonly endAt: string;
        readonly id: string;
        readonly name: string;
        readonly service: {
          readonly channelType: {
            readonly type: string;
          };
          readonly name: string;
        };
        readonly settings: {
          readonly cmDetector: CMDetector | null | undefined;
          readonly detectCm: boolean | null | undefined;
          readonly endMarginSeconds: number | null | undefined;
          readonly fileNameTemplate: string | null | undefined;
          readonly generateCaptions: boolean | null | undefined;
          readonly joinSegments: boolean | null | undefined;
          readonly poolId: string | null | undefined;
          readonly priority: number | null | undefined;
          readonly startMarginSeconds: number | null | undefined;
          readonly transcodeFrameRate: string | null | undefined;
          readonly transcodePreset: string | null | undefined;
        };
        readonly startAt: string;
      };
      readonly trial: {
        readonly plannedEndAt: string;
        readonly plannedStartAt: string;
        readonly state: AssignmentState;
        readonly tuner: number | null | undefined;
      } | null | undefined;
    }>;
    readonly tuners: ReadonlyArray<{
      readonly blocks: ReadonlyArray<{
        readonly endAt: string;
        readonly startAt: string;
      }>;
      readonly index: number;
      readonly types: ReadonlyArray<string>;
    }>;
    readonly worsened: ReadonlyArray<{
      readonly current: {
        readonly state: AssignmentState;
      };
      readonly reservation: {
        readonly id: string;
        readonly name: string;
        readonly service: {
          readonly name: string;
        };
        readonly startAt: string;
      };
      readonly trial: {
        readonly state: AssignmentState;
      } | null | undefined;
    }>;
  } | null | undefined, unknown>;
  readonly viewer: {
    readonly role: Role;
  };
};
export type reservationsConflictsReservationIdQuery = {
  response: reservationsConflictsReservationIdQuery$data;
  variables: reservationsConflictsReservationIdQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "changes"
},
v1 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "id"
},
v2 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "role",
  "storageKey": null
},
v3 = [
  {
    "kind": "Variable",
    "name": "changes",
    "variableName": "changes"
  },
  {
    "kind": "Variable",
    "name": "reservation",
    "variableName": "id"
  }
],
v4 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "id",
  "storageKey": null
},
v5 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "name",
  "storageKey": null
},
v6 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "startAt",
  "storageKey": null
},
v7 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "endAt",
  "storageKey": null
},
v8 = {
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
},
v9 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "priority",
  "storageKey": null
},
v10 = {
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
      "name": "poolId",
      "storageKey": null
    },
    {
      "alias": null,
      "args": null,
      "kind": "ScalarField",
      "name": "fileNameTemplate",
      "storageKey": null
    },
    {
      "alias": null,
      "args": null,
      "kind": "ScalarField",
      "name": "startMarginSeconds",
      "storageKey": null
    },
    {
      "alias": null,
      "args": null,
      "kind": "ScalarField",
      "name": "endMarginSeconds",
      "storageKey": null
    },
    (v9/*:: as any*/),
    {
      "alias": null,
      "args": null,
      "kind": "ScalarField",
      "name": "joinSegments",
      "storageKey": null
    },
    {
      "alias": null,
      "args": null,
      "kind": "ScalarField",
      "name": "detectCm",
      "storageKey": null
    },
    {
      "alias": null,
      "args": null,
      "kind": "ScalarField",
      "name": "generateCaptions",
      "storageKey": null
    },
    {
      "alias": null,
      "args": null,
      "kind": "ScalarField",
      "name": "transcodePreset",
      "storageKey": null
    },
    {
      "alias": null,
      "args": null,
      "kind": "ScalarField",
      "name": "transcodeFrameRate",
      "storageKey": null
    },
    {
      "alias": null,
      "args": null,
      "kind": "ScalarField",
      "name": "cmDetector",
      "storageKey": null
    }
  ],
  "storageKey": null
},
v11 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "recording",
  "storageKey": null
},
v12 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "fullStartAt",
  "storageKey": null
},
v13 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "fullEndAt",
  "storageKey": null
},
v14 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "state",
  "storageKey": null
},
v15 = {
  "alias": null,
  "args": null,
  "concreteType": "ReservationConflictAssignment",
  "kind": "LinkedField",
  "name": "trial",
  "plural": false,
  "selections": [
    (v14/*:: as any*/),
    {
      "alias": null,
      "args": null,
      "kind": "ScalarField",
      "name": "tuner",
      "storageKey": null
    },
    {
      "alias": null,
      "args": null,
      "kind": "ScalarField",
      "name": "plannedStartAt",
      "storageKey": null
    },
    {
      "alias": null,
      "args": null,
      "kind": "ScalarField",
      "name": "plannedEndAt",
      "storageKey": null
    }
  ],
  "storageKey": null
},
v16 = [
  (v14/*:: as any*/)
],
v17 = {
  "alias": null,
  "args": null,
  "concreteType": "ReservationConflictAssignment",
  "kind": "LinkedField",
  "name": "current",
  "plural": false,
  "selections": (v16/*:: as any*/),
  "storageKey": null
},
v18 = {
  "alias": null,
  "args": null,
  "concreteType": "ReservationConflictAssignment",
  "kind": "LinkedField",
  "name": "trial",
  "plural": false,
  "selections": (v16/*:: as any*/),
  "storageKey": null
},
v19 = {
  "alias": null,
  "args": null,
  "concreteType": "ReservationConflictTuner",
  "kind": "LinkedField",
  "name": "tuners",
  "plural": true,
  "selections": [
    {
      "alias": null,
      "args": null,
      "kind": "ScalarField",
      "name": "index",
      "storageKey": null
    },
    {
      "alias": null,
      "args": null,
      "kind": "ScalarField",
      "name": "types",
      "storageKey": null
    },
    {
      "alias": null,
      "args": null,
      "concreteType": "ReservationConflictBlock",
      "kind": "LinkedField",
      "name": "blocks",
      "plural": true,
      "selections": [
        (v6/*:: as any*/),
        (v7/*:: as any*/)
      ],
      "storageKey": null
    }
  ],
  "storageKey": null
};
return {
  "fragment": {
    "argumentDefinitions": [
      (v0/*:: as any*/),
      (v1/*:: as any*/)
    ],
    "kind": "Fragment",
    "metadata": null,
    "name": "reservationsConflictsReservationIdQuery",
    "selections": [
      {
        "alias": null,
        "args": null,
        "concreteType": "User",
        "kind": "LinkedField",
        "name": "viewer",
        "plural": false,
        "selections": [
          (v2/*:: as any*/)
        ],
        "storageKey": null
      },
      {
        "kind": "CatchField",
        "field": {
          "alias": null,
          "args": (v3/*:: as any*/),
          "concreteType": "ReservationConflict",
          "kind": "LinkedField",
          "name": "reservationConflict",
          "plural": false,
          "selections": [
            {
              "alias": null,
              "args": null,
              "concreteType": "ReservationConflictEntry",
              "kind": "LinkedField",
              "name": "entries",
              "plural": true,
              "selections": [
                {
                  "alias": null,
                  "args": null,
                  "concreteType": "Reservation",
                  "kind": "LinkedField",
                  "name": "reservation",
                  "plural": false,
                  "selections": [
                    (v4/*:: as any*/),
                    (v5/*:: as any*/),
                    (v6/*:: as any*/),
                    (v7/*:: as any*/),
                    {
                      "alias": null,
                      "args": null,
                      "concreteType": "Service",
                      "kind": "LinkedField",
                      "name": "service",
                      "plural": false,
                      "selections": [
                        (v5/*:: as any*/),
                        (v8/*:: as any*/)
                      ],
                      "storageKey": null
                    },
                    (v10/*:: as any*/)
                  ],
                  "storageKey": null
                },
                (v9/*:: as any*/),
                (v11/*:: as any*/),
                (v12/*:: as any*/),
                (v13/*:: as any*/),
                (v15/*:: as any*/)
              ],
              "storageKey": null
            },
            {
              "alias": null,
              "args": null,
              "concreteType": "ReservationConflictEntry",
              "kind": "LinkedField",
              "name": "worsened",
              "plural": true,
              "selections": [
                {
                  "alias": null,
                  "args": null,
                  "concreteType": "Reservation",
                  "kind": "LinkedField",
                  "name": "reservation",
                  "plural": false,
                  "selections": [
                    (v4/*:: as any*/),
                    (v5/*:: as any*/),
                    (v6/*:: as any*/),
                    {
                      "alias": null,
                      "args": null,
                      "concreteType": "Service",
                      "kind": "LinkedField",
                      "name": "service",
                      "plural": false,
                      "selections": [
                        (v5/*:: as any*/)
                      ],
                      "storageKey": null
                    }
                  ],
                  "storageKey": null
                },
                (v17/*:: as any*/),
                (v18/*:: as any*/)
              ],
              "storageKey": null
            },
            (v19/*:: as any*/)
          ],
          "storageKey": null
        },
        "to": "RESULT"
      }
    ],
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [
      (v1/*:: as any*/),
      (v0/*:: as any*/)
    ],
    "kind": "Operation",
    "name": "reservationsConflictsReservationIdQuery",
    "selections": [
      {
        "alias": null,
        "args": null,
        "concreteType": "User",
        "kind": "LinkedField",
        "name": "viewer",
        "plural": false,
        "selections": [
          (v2/*:: as any*/),
          (v4/*:: as any*/)
        ],
        "storageKey": null
      },
      {
        "alias": null,
        "args": (v3/*:: as any*/),
        "concreteType": "ReservationConflict",
        "kind": "LinkedField",
        "name": "reservationConflict",
        "plural": false,
        "selections": [
          {
            "alias": null,
            "args": null,
            "concreteType": "ReservationConflictEntry",
            "kind": "LinkedField",
            "name": "entries",
            "plural": true,
            "selections": [
              {
                "alias": null,
                "args": null,
                "concreteType": "Reservation",
                "kind": "LinkedField",
                "name": "reservation",
                "plural": false,
                "selections": [
                  (v4/*:: as any*/),
                  (v5/*:: as any*/),
                  (v6/*:: as any*/),
                  (v7/*:: as any*/),
                  {
                    "alias": null,
                    "args": null,
                    "concreteType": "Service",
                    "kind": "LinkedField",
                    "name": "service",
                    "plural": false,
                    "selections": [
                      (v5/*:: as any*/),
                      (v8/*:: as any*/),
                      (v4/*:: as any*/)
                    ],
                    "storageKey": null
                  },
                  (v10/*:: as any*/)
                ],
                "storageKey": null
              },
              (v9/*:: as any*/),
              (v11/*:: as any*/),
              (v12/*:: as any*/),
              (v13/*:: as any*/),
              (v15/*:: as any*/)
            ],
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "concreteType": "ReservationConflictEntry",
            "kind": "LinkedField",
            "name": "worsened",
            "plural": true,
            "selections": [
              {
                "alias": null,
                "args": null,
                "concreteType": "Reservation",
                "kind": "LinkedField",
                "name": "reservation",
                "plural": false,
                "selections": [
                  (v4/*:: as any*/),
                  (v5/*:: as any*/),
                  (v6/*:: as any*/),
                  {
                    "alias": null,
                    "args": null,
                    "concreteType": "Service",
                    "kind": "LinkedField",
                    "name": "service",
                    "plural": false,
                    "selections": [
                      (v5/*:: as any*/),
                      (v4/*:: as any*/)
                    ],
                    "storageKey": null
                  }
                ],
                "storageKey": null
              },
              (v17/*:: as any*/),
              (v18/*:: as any*/)
            ],
            "storageKey": null
          },
          (v19/*:: as any*/)
        ],
        "storageKey": null
      }
    ]
  },
  "params": {
    "id": "6c3e1ac4998b6d9eb8ec471fd31f6dc47c36f1920b8f1aa7fec4454c9fb0c4a7",
    "metadata": {},
    "name": "reservationsConflictsReservationIdQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "c8e70c62aa3d5b715879ea318ccd8370";

export default node;
