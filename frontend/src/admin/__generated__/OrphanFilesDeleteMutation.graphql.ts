/**
 * @generated SignedSource<<088373b8d9e2111d946cf1c1a6900953>>
 * @relayHash beab0fca61eae7a7983154dbc54b7f22
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 7ec6c835b3de2e0d8b55cba4c59d36a9ca400039555005e46e8be9d42e263839

import { ConcreteRequest } from 'relay-runtime';
export type OrphanFileInput = {
  path: string;
  poolId?: string | null | undefined;
  segmentDir: boolean;
};
export type OrphanFilesDeleteMutation$variables = {
  files: ReadonlyArray<OrphanFileInput>;
};
export type OrphanFilesDeleteMutation$data = {
  readonly deleteOrphanFiles: {
    readonly deleted: number;
    readonly skipped: number;
  };
};
export type OrphanFilesDeleteMutation = {
  response: OrphanFilesDeleteMutation$data;
  variables: OrphanFilesDeleteMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "files"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "files",
        "variableName": "files"
      }
    ],
    "concreteType": "DeleteOrphanFilesPayload",
    "kind": "LinkedField",
    "name": "deleteOrphanFiles",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "deleted",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "skipped",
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
    "name": "OrphanFilesDeleteMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "OrphanFilesDeleteMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "cacheID": "beab0fca61eae7a7983154dbc54b7f22",
    "id": "7ec6c835b3de2e0d8b55cba4c59d36a9ca400039555005e46e8be9d42e263839",
    "metadata": {},
    "name": "OrphanFilesDeleteMutation",
    "operationKind": "mutation",
    "text": "mutation OrphanFilesDeleteMutation(\n  $files: [OrphanFileInput!]!\n) {\n  deleteOrphanFiles(files: $files) {\n    deleted\n    skipped\n  }\n}\n"
  }
};
})();

(node as any).hash = "01aa7d10700924d0713e64e10a33dd20";

export default node;
