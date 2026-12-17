/**
 * @generated SignedSource<<4fa34bc750e14259c2964e88fc6f964d>>
 * @relayHash a77e57a5f22815abf04b2cbe453e263a
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 34052565496df9b27cfc3181a71bc03b0e04fb0ba446f30720e66529b9217864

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
    "id": "34052565496df9b27cfc3181a71bc03b0e04fb0ba446f30720e66529b9217864",
    "metadata": {},
    "name": "DramaEpisodeWatchStatusQuery",
    "operationKind": "query",
    "text": "query DramaEpisodeWatchStatusQuery(\n  $seriesId: Int!\n) {\n  dramaWatchStatus(seriesId: $seriesId)\n}\n"
  }
};
})();

(node as any).hash = "16da7ca16e2970c76e6116249b446c84";

export default node;
