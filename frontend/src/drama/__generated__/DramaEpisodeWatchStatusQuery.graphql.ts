/**
 * @generated SignedSource<<6e152ddade360f4ec5bef87b0e1034b3>>
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

import { ConcreteRequest } from 'relay-runtime';
export type DramaWatchStatus = "COMPLETED" | "WANNA_WATCH" | "WATCHING" | "%future added value";
export type DramaEpisodeWatchStatusQuery$variables = {
  seriesId: number;
};
export type DramaEpisodeWatchStatusQuery$data = {
  readonly dramaWatchStatus: DramaWatchStatus | null | undefined;
};
export type DramaEpisodeWatchStatusQuery = {
  response: DramaEpisodeWatchStatusQuery$data;
  variables: DramaEpisodeWatchStatusQuery$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "seriesId"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "seriesId",
        "variableName": "seriesId"
      }
    ],
    "kind": "ScalarField",
    "name": "dramaWatchStatus",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "DramaEpisodeWatchStatusQuery",
    "selections": (v1/*:: as any*/),
    "type": "Query",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "DramaEpisodeWatchStatusQuery",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "cacheID": "a77e57a5f22815abf04b2cbe453e263a",
    "id": null,
    "metadata": {},
    "name": "DramaEpisodeWatchStatusQuery",
    "operationKind": "query",
    "text": "query DramaEpisodeWatchStatusQuery(\n  $seriesId: Int!\n) {\n  dramaWatchStatus(seriesId: $seriesId)\n}\n"
  }
};
})();

(node as any).hash = "16da7ca16e2970c76e6116249b446c84";

export default node;
