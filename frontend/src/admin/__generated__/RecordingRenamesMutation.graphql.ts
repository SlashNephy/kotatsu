/**
 * @generated SignedSource<<e403420e90f9267d85dd65f18992306a>>
 * @relayHash e6ddc65790361532a5c8e1a80222d610
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 40c5d397c5caf84b08324ff6ad1757dbd9cff9762138966eec5e64f6f1b675da

import { ConcreteRequest } from 'relay-runtime';
export type RecordingRenamesMutation$variables = {
  ids: ReadonlyArray<string>;
};
export type RecordingRenamesMutation$data = {
  readonly renameRecordingFiles: {
    readonly failed: number;
    readonly renamed: number;
    readonly skipped: number;
  };
};
export type RecordingRenamesMutation = {
  response: RecordingRenamesMutation$data;
  variables: RecordingRenamesMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "ids"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "ids",
        "variableName": "ids"
      }
    ],
    "concreteType": "RenameRecordingFilesPayload",
    "kind": "LinkedField",
    "name": "renameRecordingFiles",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "renamed",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "skipped",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "failed",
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
    "name": "RecordingRenamesMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "RecordingRenamesMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "cacheID": "e6ddc65790361532a5c8e1a80222d610",
    "id": "40c5d397c5caf84b08324ff6ad1757dbd9cff9762138966eec5e64f6f1b675da",
    "metadata": {},
    "name": "RecordingRenamesMutation",
    "operationKind": "mutation",
    "text": "mutation RecordingRenamesMutation(\n  $ids: [ID!]!\n) {\n  renameRecordingFiles(ids: $ids) {\n    renamed\n    skipped\n    failed\n  }\n}\n"
  }
};
})();

(node as any).hash = "53819915f46951cc6c8f8c9041dfb0db";

export default node;
