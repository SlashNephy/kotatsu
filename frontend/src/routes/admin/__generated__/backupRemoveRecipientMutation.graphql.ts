/**
 * @generated SignedSource<<d2cdeac98115dbda7403a493238d2046>>
 * @relayHash 12d6c4fa202be7273052eb7acf792f29
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID c3127993c152a69886bf0746b209c4ad8a300cafd4aeee7d9fcdc944ceb4d104

import { ConcreteRequest } from 'relay-runtime';
export type backupRemoveRecipientMutation$variables = {
  recipient: string;
};
export type backupRemoveRecipientMutation$data = {
  readonly removeBackupRecipient: {
    readonly settings: {
      readonly updatedAt: string | null | undefined;
    };
  };
};
export type backupRemoveRecipientMutation = {
  response: backupRemoveRecipientMutation$data;
  variables: backupRemoveRecipientMutation$variables;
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
    "name": "removeBackupRecipient",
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
    "name": "backupRemoveRecipientMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "backupRemoveRecipientMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "c3127993c152a69886bf0746b209c4ad8a300cafd4aeee7d9fcdc944ceb4d104",
    "metadata": {},
    "name": "backupRemoveRecipientMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "d72258128cb249414c889f98a38a24cf";

export default node;
