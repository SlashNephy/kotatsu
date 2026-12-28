/**
 * @generated SignedSource<<bd61857b9db0b766ecd5114bb59693af>>
 * @relayHash f9911c1366dd5818e69daa515408944b
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 0229ebbb4f87ed26681090c16ce50128f15b21bee0663a19c8afc401c01ea85b

import { ConcreteRequest } from 'relay-runtime';
export type LogLevel = "ERROR" | "INFO" | "WARN" | "%future added value";
export type LogSourceFailure = "HTTP_ERROR" | "TIMEOUT" | "UNREACHABLE" | "UNSUPPORTED" | "%future added value";
export type LogSourceKind = "KOTATSU" | "TUNER_SERVER" | "%future added value";
export type logsQuery$variables = Record<PropertyKey, never>;
export type logsQuery$data = {
  readonly logReport: {
    readonly instanceId: string;
    readonly redactHosts: ReadonlyArray<string>;
    readonly roles: ReadonlyArray<string>;
    readonly sources: ReadonlyArray<{
      readonly arch: string;
      readonly failure: LogSourceFailure | null | undefined;
      readonly kind: LogSourceKind;
      readonly lines: ReadonlyArray<{
        readonly inferred: boolean;
        readonly level: LogLevel;
        readonly text: string;
        readonly time: number;
      }>;
      readonly os: string;
      readonly runtime: string;
      readonly total: number;
      readonly version: string;
    }>;
  };
  readonly systemStatus: {
    readonly tuners: ReadonlyArray<{
      readonly name: string;
      readonly types: ReadonlyArray<string>;
    }>;
  };
  readonly version: {
    readonly version: string;
  };
};
export type logsQuery = {
  response: logsQuery$data;
  variables: logsQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "version",
  "storageKey": null
},
v1 = [
  {
    "alias": null,
    "args": null,
    "concreteType": "AppVersion",
    "kind": "LinkedField",
    "name": "version",
    "plural": false,
    "selections": [
      (v0/*:: as any*/)
    ],
    "storageKey": null
  },
  {
    "alias": null,
    "args": null,
    "concreteType": "LogReport",
    "kind": "LinkedField",
    "name": "logReport",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "concreteType": "LogSource",
        "kind": "LinkedField",
        "name": "sources",
        "plural": true,
        "selections": [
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
            "name": "total",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "failure",
            "storageKey": null
          },
          (v0/*:: as any*/),
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "os",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "arch",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "runtime",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "concreteType": "LogLine",
            "kind": "LinkedField",
            "name": "lines",
            "plural": true,
            "selections": [
              {
                "alias": null,
                "args": null,
                "kind": "ScalarField",
                "name": "time",
                "storageKey": null
              },
              {
                "alias": null,
                "args": null,
                "kind": "ScalarField",
                "name": "level",
                "storageKey": null
              },
              {
                "alias": null,
                "args": null,
                "kind": "ScalarField",
                "name": "inferred",
                "storageKey": null
              },
              {
                "alias": null,
                "args": null,
                "kind": "ScalarField",
                "name": "text",
                "storageKey": null
              }
            ],
            "storageKey": null
          }
        ],
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "redactHosts",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "instanceId",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "roles",
        "storageKey": null
      }
    ],
    "storageKey": null
  },
  {
    "alias": null,
    "args": null,
    "concreteType": "SystemStatus",
    "kind": "LinkedField",
    "name": "systemStatus",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "concreteType": "Tuner",
        "kind": "LinkedField",
        "name": "tuners",
        "plural": true,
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
            "name": "types",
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
    "name": "logsQuery",
    "selections": (v1/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "logsQuery",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "0229ebbb4f87ed26681090c16ce50128f15b21bee0663a19c8afc401c01ea85b",
    "metadata": {},
    "name": "logsQuery",
    "operationKind": "query",
    "text": null
  }
};
})();

(node as any).hash = "9a4e79d06f7c78a2c79eaa8b7cb7ff4d";

export default node;
