/**
 * @generated SignedSource<<af21ffbc200969a8b4189b0295368dd7>>
 * @relayHash a6049028cd5aca48b89700e9981d7198
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 86ee194544273d297471c48d70db0a676cd9eb63372f9cc27d5ecebfdfb1a6a4

import { ConcreteRequest } from 'relay-runtime';
export type SiteSearchLibraryFilesQuery$variables = {
  first: number;
  query: string;
};
export type SiteSearchLibraryFilesQuery$data = {
  readonly siteSearch: {
    readonly libraryFiles: {
      readonly hasMore: boolean;
      readonly hits: ReadonlyArray<{
        readonly entry: {
          readonly name: string;
          readonly path: string;
        };
        readonly folderNames: ReadonlyArray<string>;
        readonly library: {
          readonly name: string;
        };
      }>;
      readonly incompleteLibraries: ReadonlyArray<string>;
    };
  };
};
export type SiteSearchLibraryFilesQuery = {
  response: SiteSearchLibraryFilesQuery$data;
  variables: SiteSearchLibraryFilesQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "first"
},
v1 = {
  "defaultValue": null,
  "kind": "LocalArgument",
  "name": "query"
},
v2 = {
  "alias": null,
  "args": null,
  "kind": "ScalarField",
  "name": "name",
  "storageKey": null
},
v3 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "query",
        "variableName": "query"
      }
    ],
    "concreteType": "SiteSearch",
    "kind": "LinkedField",
    "name": "siteSearch",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": [
          {
            "kind": "Variable",
            "name": "first",
            "variableName": "first"
          }
        ],
        "concreteType": "SiteSearchLibraryFiles",
        "kind": "LinkedField",
        "name": "libraryFiles",
        "plural": false,
        "selections": [
          {
            "alias": null,
            "args": null,
            "concreteType": "SiteSearchLibraryHit",
            "kind": "LinkedField",
            "name": "hits",
            "plural": true,
            "selections": [
              {
                "alias": null,
                "args": null,
                "concreteType": "Library",
                "kind": "LinkedField",
                "name": "library",
                "plural": false,
                "selections": [
                  (v2/*:: as any*/)
                ],
                "storageKey": null
              },
              {
                "alias": null,
                "args": null,
                "concreteType": "LibraryEntry",
                "kind": "LinkedField",
                "name": "entry",
                "plural": false,
                "selections": [
                  (v2/*:: as any*/),
                  {
                    "alias": null,
                    "args": null,
                    "kind": "ScalarField",
                    "name": "path",
                    "storageKey": null
                  }
                ],
                "storageKey": null
              },
              {
                "alias": null,
                "args": null,
                "kind": "ScalarField",
                "name": "folderNames",
                "storageKey": null
              }
            ],
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "hasMore",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "incompleteLibraries",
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
    "argumentDefinitions": [
      (v0/*:: as any*/),
      (v1/*:: as any*/)
    ],
    "kind": "Fragment",
    "metadata": null,
    "name": "SiteSearchLibraryFilesQuery",
    "selections": (v3/*:: as any*/),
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
    "name": "SiteSearchLibraryFilesQuery",
    "selections": (v3/*:: as any*/)
  },
  "params": {
    "cacheID": "a6049028cd5aca48b89700e9981d7198",
    "id": "86ee194544273d297471c48d70db0a676cd9eb63372f9cc27d5ecebfdfb1a6a4",
    "metadata": {},
    "name": "SiteSearchLibraryFilesQuery",
    "operationKind": "query",
    "text": "query SiteSearchLibraryFilesQuery(\n  $query: String!\n  $first: Int!\n) {\n  siteSearch(query: $query) {\n    libraryFiles(first: $first) {\n      hits {\n        library {\n          name\n        }\n        entry {\n          name\n          path\n        }\n        folderNames\n      }\n      hasMore\n      incompleteLibraries\n    }\n  }\n}\n"
  }
};
})();

(node as any).hash = "304f7bcfaf773b988d89b5ab4c5acef2";

export default node;
