/**
 * @generated SignedSource<<ba6b15702a06263222547bdc675022b9>>
 * @relayHash cef6a676ac79ffb2a78c06101f815284
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID b1a598e879fc355bcdcfa357c2fbf3dad245db67e12e860e99447d1aeffc8019

import { ConcreteRequest } from 'relay-runtime';
export type backupAddRecipientMutation$variables = {
  recipient: string;
};
export type backupAddRecipientMutation$data = {
  readonly addBackupRecipient: {
    readonly settings: {
      readonly updatedAt: string | null | undefined;
    };
  };
};
export type backupAddRecipientMutation = {
  response: backupAddRecipientMutation$data;
  variables: backupAddRecipientMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "recipient"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "recipient",
        "variableName": "recipient"
      }
    ],
    "concreteType": "BackupStatus",
    "kind": "LinkedField",
    "name": "addBackupRecipient",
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
    "name": "backupAddRecipientMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "backupAddRecipientMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "b1a598e879fc355bcdcfa357c2fbf3dad245db67e12e860e99447d1aeffc8019",
    "metadata": {},
    "name": "backupAddRecipientMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "a0992d71eddd7b5f57eeb47e7dcb7e94";

export default node;
