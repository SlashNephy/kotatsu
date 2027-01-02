/**
 * @generated SignedSource<<b69f06fca0d0032e045009cd3aa96d29>>
 * @relayHash 84317469ddf54f7949a555d928534152
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 8b88644f9e254ca55e007edbb33f7b8f3a881e033661f604ead4548b27e0c866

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
        readonly program: {
          readonly id: string;
        } | null | undefined;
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
      readonly overtimes: ReadonlyArray<{
        readonly endAt: string;
        readonly reservation: {
          readonly id: string;
          readonly name: string;
          readonly service: {
            readonly name: string;
          };
        };
        readonly startAt: string;
      }>;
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
  "concreteType": "Program",
  "kind": "LinkedField",
  "name": "program",
  "plural": false,
  "selections": [
    (v4/*:: as any*/)
  ],
  "storageKey": null
},
v9 = {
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
v10 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "priority",
  "storageKey": null
},
v11 = {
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
    (v10/*:: as any*/),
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
v12 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "recording",
  "storageKey": null
},
v13 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "fullStartAt",
  "storageKey": null
},
v14 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "fullEndAt",
  "storageKey": null
},
v15 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "state",
  "storageKey": null
},
v16 = {
  "alias": null,
  "args": null,
  "concreteType": "ReservationConflictAssignment",
  "kind": "LinkedField",
  "name": "trial",
  "plural": false,
  "selections": [
    (v15/*:: as any*/),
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
v17 = {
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
},
v18 = [
  (v15/*:: as any*/)
],
v19 = {
  "alias": null,
  "args": null,
  "concreteType": "ReservationConflictAssignment",
  "kind": "LinkedField",
  "name": "current",
  "plural": false,
  "selections": (v18/*:: as any*/),
  "storageKey": null
},
v20 = {
  "alias": null,
  "args": null,
  "concreteType": "ReservationConflictAssignment",
  "kind": "LinkedField",
  "name": "trial",
  "plural": false,
  "selections": (v18/*:: as any*/),
  "storageKey": null
},
v21 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "index",
  "storageKey": null
},
v22 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "types",
  "storageKey": null
},
v23 = {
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
},
v24 = {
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
                    (v8/*:: as any*/),
                    {
                      "alias": null,
                      "args": null,
                      "concreteType": "Service",
                      "kind": "LinkedField",
                      "name": "service",
                      "plural": false,
                      "selections": [
                        (v5/*:: as any*/),
                        (v9/*:: as any*/)
                      ],
                      "storageKey": null
                    },
                    (v11/*:: as any*/)
                  ],
                  "storageKey": null
                },
                (v10/*:: as any*/),
                (v12/*:: as any*/),
                (v13/*:: as any*/),
                (v14/*:: as any*/),
                (v16/*:: as any*/)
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
                    (v17/*:: as any*/)
                  ],
                  "storageKey": null
                },
                (v19/*:: as any*/),
                (v20/*:: as any*/)
              ],
              "storageKey": null
            },
            {
              "alias": null,
              "args": null,
              "concreteType": "ReservationConflictTuner",
              "kind": "LinkedField",
              "name": "tuners",
              "plural": true,
              "selections": [
                (v21/*:: as any*/),
                (v22/*:: as any*/),
                (v23/*:: as any*/),
                {
                  "alias": null,
                  "args": null,
                  "concreteType": "ReservationConflictOvertime",
                  "kind": "LinkedField",
                  "name": "overtimes",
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
                        (v17/*:: as any*/)
                      ],
                      "storageKey": null
                    },
                    (v6/*:: as any*/),
                    (v7/*:: as any*/)
                  ],
                  "storageKey": null
                }
              ],
              "storageKey": null
            }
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
                  (v8/*:: as any*/),
                  {
                    "alias": null,
                    "args": null,
                    "concreteType": "Service",
                    "kind": "LinkedField",
                    "name": "service",
                    "plural": false,
                    "selections": [
                      (v5/*:: as any*/),
                      (v9/*:: as any*/),
                      (v4/*:: as any*/)
                    ],
                    "storageKey": null
                  },
                  (v11/*:: as any*/)
                ],
                "storageKey": null
              },
              (v10/*:: as any*/),
              (v12/*:: as any*/),
              (v13/*:: as any*/),
              (v14/*:: as any*/),
              (v16/*:: as any*/)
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
                  (v24/*:: as any*/)
                ],
                "storageKey": null
              },
              (v19/*:: as any*/),
              (v20/*:: as any*/)
            ],
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "concreteType": "ReservationConflictTuner",
            "kind": "LinkedField",
            "name": "tuners",
            "plural": true,
            "selections": [
              (v21/*:: as any*/),
              (v22/*:: as any*/),
              (v23/*:: as any*/),
              {
                "alias": null,
                "args": null,
                "concreteType": "ReservationConflictOvertime",
                "kind": "LinkedField",
                "name": "overtimes",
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
                      (v24/*:: as any*/)
                    ],
                    "storageKey": null
                  },
                  (v6/*:: as any*/),
                  (v7/*:: as any*/)
                ],
                "storageKey": null
              }
            ],
            "storageKey": null
          }
        ],
        "storageKey": null
      }
    ]
  },
  "params": {
    "id": "8b88644f9e254ca55e007edbb33f7b8f3a881e033661f604ead4548b27e0c866",
    "metadata": {},
    "name": "reservationsConflictsReservationIdQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "8740ba590fdb17b30b05ac9c327cc513";

export default node;
