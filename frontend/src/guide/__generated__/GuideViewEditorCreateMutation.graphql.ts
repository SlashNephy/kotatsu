/**
 * @generated SignedSource<<e863b3ef47a5638a70480fb1108a83e5>>
 * @relayHash 16d684ffcfde17b0f1103c76597e7663
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 4692b8ccfd82ff7179e02d9ceb5e17fbec72ecb3ab650ccd4f34a9aecbcb836f

import { ConcreteRequest } from 'relay-runtime';
export type GuideViewInput = {
  excludeGenres?: ReadonlyArray<GenreInput> | null | undefined;
  freeOnly?: boolean;
  genres?: ReadonlyArray<GenreInput> | null | undefined;
  hideEmptyServices?: boolean;
  minDurationSeconds?: number | null | undefined;
  name: string;
  services?: ReadonlyArray<string> | null | undefined;
};
export type GenreInput = {
  lv1: number;
  lv2?: number | null | undefined;
};
export type GuideViewEditorCreateMutation$variables = {
  input: GuideViewInput;
};
export type GuideViewEditorCreateMutation$data = {
  readonly createGuideView: {
    readonly excludeGenres: ReadonlyArray<{
      readonly lv1: number;
      readonly lv2: number | null | undefined;
    }>;
    readonly freeOnly: boolean;
    readonly genres: ReadonlyArray<{
      readonly lv1: number;
      readonly lv2: number | null | undefined;
    }>;
    readonly hideEmptyServices: boolean;
    readonly id: string;
    readonly minDurationSeconds: number | null | undefined;
    readonly name: string;
    readonly services: ReadonlyArray<{
      readonly id: string;
    }>;
  };
};
export type GuideViewEditorCreateMutation = {
  response: GuideViewEditorCreateMutation$data;
  variables: GuideViewEditorCreateMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "input"
  }
],
v1 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "id",
  "storageKey": null
},
v2 = [
  {
    "alias": null,
    "args": null,
    "kind": "ScalarField",
    "name": "lv1",
    "storageKey": null
  },
  {
    "alias": null,
    "args": null,
    "kind": "ScalarField",
    "name": "lv2",
    "storageKey": null
  }
],
v3 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "input",
        "variableName": "input"
      }
    ],
    "concreteType": "GuideView",
    "kind": "LinkedField",
    "name": "createGuideView",
    "plural": false,
    "selections": [
      (v1/*:: as any*/),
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
        "concreteType": "GenreCondition",
        "kind": "LinkedField",
        "name": "genres",
        "plural": true,
        "selections": (v2/*:: as any*/),
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "concreteType": "GenreCondition",
        "kind": "LinkedField",
        "name": "excludeGenres",
        "plural": true,
        "selections": (v2/*:: as any*/),
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "minDurationSeconds",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "concreteType": "Service",
        "kind": "LinkedField",
        "name": "services",
        "plural": true,
        "selections": [
          (v1/*:: as any*/)
        ],
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "hideEmptyServices",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "freeOnly",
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
    "name": "GuideViewEditorCreateMutation",
    "selections": (v3/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "GuideViewEditorCreateMutation",
    "selections": (v3/*:: as any*/)
  },
  "params": {
    "cacheID": "16d684ffcfde17b0f1103c76597e7663",
    "id": "4692b8ccfd82ff7179e02d9ceb5e17fbec72ecb3ab650ccd4f34a9aecbcb836f",
    "metadata": {},
    "name": "GuideViewEditorCreateMutation",
    "operationKind": "mutation",
    "text": "mutation GuideViewEditorCreateMutation(\n  $input: GuideViewInput!\n) {\n  createGuideView(input: $input) {\n    id\n    name\n    genres {\n      lv1\n      lv2\n    }\n    excludeGenres {\n      lv1\n      lv2\n    }\n    minDurationSeconds\n    services {\n      id\n    }\n    hideEmptyServices\n    freeOnly\n  }\n}\n"
  }
};
})();

(node as any).hash = "65faf6fbb6520bd225ac5b7042b4a929";

export default node;
