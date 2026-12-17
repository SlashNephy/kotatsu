/**
 * @generated SignedSource<<e72c86240ebbf7b8e67a42f5c63c749f>>
 * @relayHash fe605369e505b8fc4d15abf7ebc31473
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 21bf5306ed0f2e81a70cdc56036a855068250031ba5a48f933d373851e5e92cb

import { ConcreteRequest } from 'relay-runtime';
export type BackupSettingsInput = {
  generations?: number | null | undefined;
  intervalHours?: number | null | undefined;
  recipients?: ReadonlyArray<string> | null | undefined;
};
export type backupMutation$variables = {
  input: BackupSettingsInput;
};
export type backupMutation$data = {
  readonly updateBackupSettings: {
    readonly settings: {
      readonly updatedAt: string | null | undefined;
    };
  };
};
export type backupMutation = {
  response: backupMutation$data;
  variables: backupMutation$variables;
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
    "concreteType": "BackupStatus",
    "kind": "LinkedField",
    "name": "updateBackupSettings",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "concreteType": "BackupSettings",
        "kind": "LinkedField",
        "name": "settings",
        "plural": false,
        "selections": [
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "updatedAt",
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
    "name": "backupMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "backupMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "21bf5306ed0f2e81a70cdc56036a855068250031ba5a48f933d373851e5e92cb",
    "metadata": {},
    "name": "backupMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "a30d00a679bc353fa682b749d5077a61";

export default node;
