/**
 * @generated SignedSource<<b1a860e0be6d5f87a533fcd78743f850>>
 * @relayHash b326e4488e5150bc8074f35b9ca7024c
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 21859a819f32f4eec64da8cf1280c69578369572784b23e4d6dfe56e4f97de3d

import { ConcreteRequest } from 'relay-runtime';
export type LibraryArtifactsQuery$variables = Record<PropertyKey, never>;
export type LibraryArtifactsQuery$data = {
  readonly libraryArtifacts: {
    readonly files: number;
    readonly size: number;
  };
};
export type LibraryArtifactsQuery = {
  response: LibraryArtifactsQuery$data;
  variables: LibraryArtifactsQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "alias": null,
    "args": null,
    "concreteType": "LibraryArtifacts",
    "kind": "LinkedField",
    "name": "libraryArtifacts",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "size",
        "storageKey": null
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "files",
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
    "name": "LibraryArtifactsQuery",
    "selections": (v0/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": [],
    "kind": "Operation",
    "name": "LibraryArtifactsQuery",
    "selections": (v0/*:: as any*/)
  },
  "params": {
    "cacheID": "b326e4488e5150bc8074f35b9ca7024c",
    "id": "21859a819f32f4eec64da8cf1280c69578369572784b23e4d6dfe56e4f97de3d",
    "metadata": {},
    "name": "LibraryArtifactsQuery",
    "operationKind": "query",
    "text": "query LibraryArtifactsQuery {\n  libraryArtifacts {\n    size\n    files\n  }\n}\n"
  }
};
})();

(node as any).hash = "d7be2bc002dac52add7515e37ce77a4f";

export default node;
