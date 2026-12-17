/**
 * @generated SignedSource<<d6ac98af2e0cfd6ad529392e5c1038dc>>
 * @relayHash 326836017b5c7ffb7b3d6b815c293d24
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 1ef4b742a53192399d6709b93e58f3674f72fd6a196ff7fe9684398a3573938c

import { ConcreteRequest } from 'relay-runtime';
export type useTimeshiftRatesQuery$variables = {
  at: string;
  service: string;
};
export type useTimeshiftRatesQuery$data = {
  readonly timeshiftStreamRates: {
    readonly audioBps: number;
    readonly otherBps: number;
    readonly psiBps: number;
    readonly unknownBps: number;
    readonly videoBps: number;
  } | null | undefined;
};
export type useTimeshiftRatesQuery = {
  response: useTimeshiftRatesQuery$data;
  variables: useTimeshiftRatesQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "at"
},
v1 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "service"
},
v2 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "at",
        "variableName": "at"
      },
      {
        "kind": "Variable",
        "name": "service",
        "variableName": "service"
      }
    ],
    "concreteType": "TimeshiftStreamRates",
    "kind": "LinkedField",
    "name": "timeshiftStreamRates",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "videoBps",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "audioBps",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "otherBps",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "psiBps",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "unknownBps",
        "storageKey": null
      }
    ],
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": [
      (v0/*:: as any*/),
      (v1/*:: as any*/)
    ],
    "kind": "Fragment",
    "metadata": null,
    "name": "useTimeshiftRatesQuery",
    "selections": (v2/*:: as any*/),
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
    "name": "useTimeshiftRatesQuery",
    "selections": (v2/*:: as any*/)
  },
  "params": {
    "cacheID": "326836017b5c7ffb7b3d6b815c293d24",
    "id": "1ef4b742a53192399d6709b93e58f3674f72fd6a196ff7fe9684398a3573938c",
    "metadata": {},
    "name": "useTimeshiftRatesQuery",
    "operationKind": "query",
    "text": "query useTimeshiftRatesQuery(\n  $service: ID!\n  $at: Time!\n) {\n  timeshiftStreamRates(service: $service, at: $at) {\n    videoBps\n    audioBps\n    otherBps\n    psiBps\n    unknownBps\n  }\n}\n"
  }
};
})();

(node as any).hash = "0e81788fd310fc9bfdb97304d26f322e";

export default node;
