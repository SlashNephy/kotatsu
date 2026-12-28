/**
 * @generated SignedSource<<30af801ffe64c1601a012c77eeba4b36>>
 * @relayHash 3ecdfdb3ffe82aa159d724df4e978e62
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 8692b09fac29170ce94e54abe3dae837373300412547cc9d1de492cb170600e5

import { ConcreteRequest } from 'relay-runtime';
export type DrcsGlyphInput = {
  depth: number;
  height: number;
  pattern: string;
  width: number;
};
export type UnknownDRCSReporterMutation$variables = {
  glyphs: ReadonlyArray<DrcsGlyphInput>;
};
export type UnknownDRCSReporterMutation$data = {
  readonly reportUnknownDrcs: boolean;
};
export type UnknownDRCSReporterMutation = {
  response: UnknownDRCSReporterMutation$data;
  variables: UnknownDRCSReporterMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "glyphs"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "glyphs",
        "variableName": "glyphs"
      }
    ],
    "kind": "ScalarField",
    "name": "reportUnknownDrcs",
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "UnknownDRCSReporterMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "UnknownDRCSReporterMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "8692b09fac29170ce94e54abe3dae837373300412547cc9d1de492cb170600e5",
    "metadata": {},
    "name": "UnknownDRCSReporterMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "e964f8127395276d650e39437710f7a4";

export default node;
